package core

import (
	"context"
	"errors"
)

// Resolve the whole graph before scheduling anything, including mutations.
// Unrelated jobs in one wave can share scans, even with forward references.
func (e *Engine) schedule(ctx context.Context, jobs []Job, per int) ([]Result, error) {
	graph := false
	for _, j := range jobs {
		if j.ID != "" || j.InputFrom != "" || len(j.After)+len(j.AfterAny) > 0 {
			graph = true
			break
		}
	}
	if !graph {
		return e.wave(ctx, jobs, per), nil
	}
	ids := map[string]int{}
	for i, j := range jobs {
		if j.ID == "" {
			continue
		}
		if _, ok := ids[j.ID]; ok || !label().MatchString(j.ID) {
			return nil, errors.New("invalid or duplicate id")
		}
		ids[j.ID] = i
	}
	var deps [MaxJobs]uint32
	var readers [MaxJobs]int
	for i, j := range jobs {
		for part, names := range [][]string{j.After, j.AfterAny, {j.InputFrom}} {
			for _, name := range names {
				if part == 2 && name == "" {
					continue
				}
				k, ok := ids[name]
				if !ok {
					return nil, errors.New("unknown dependency")
				}
				deps[i] |= 1 << k
			}
		}
		if j.InputFrom != "" {
			readers[ids[j.InputFrom]]++
		}
		if j.InputFrom != "" && (j.Input != "" || !acceptsInput(j.Op)) {
			return nil, errors.New("input_from requires an input consumer without literal input")
		}
	}
	var waves [][]int
	var done uint32
	for done != uint32(1)<<len(jobs)-1 {
		var ready []int
		for i := range jobs {
			if done&(1<<i) == 0 && deps[i]&^done == 0 {
				ready = append(ready, i)
			}
		}
		if len(ready) == 0 {
			return nil, errors.New("cyclic dependencies")
		}
		waves = append(waves, ready)
		for _, i := range ready {
			done |= 1 << i
		}
	}
	results := make([]Result, len(jobs))
	for _, wave := range waves {
		var pending []Job
		var indices []int
		for _, i := range wave {
			j := jobs[i]
			j.relay = j.OmitText && readers[i] > 0 && !j.Compact
			skip := false
			for _, name := range j.After {
				if results[ids[name]].Failed() {
					skip = true
				}
			}
			if j.InputFrom != "" {
				k := ids[j.InputFrom]
				src := results[k]
				if jobs[k].Events != "" || src.Incomplete || src.Failed() || src.Truncated || src.Log != nil || !producesText(src.Op) || len(src.Text) > MaxInput {
					skip = true
				}
				j.Input = src.Text
				// Pending consumers share the same immutable string. Release the
				// result's reference as soon as the last consumer is scheduled.
				readers[k]--
				if readers[k] == 0 && jobs[k].OmitText {
					results[k].omitText()
				}
			}
			if skip {
				if !label().MatchString(j.Op) {
					j.Op = "unknown"
				}
				results[i] = Result{Op: j.Op, Status: "skipped", Error: "dependency failed or incomplete text"}
				continue
			}
			pending = append(pending, j)
			indices = append(indices, i)
		}
		for k, r := range e.wave(ctx, pending, per) {
			results[indices[k]] = r
		}
	}
	return results, nil
}
