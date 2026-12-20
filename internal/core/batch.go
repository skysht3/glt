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
		if j.ID != "" || j.InputFrom != "" || j.HitsFrom != "" || j.OmitItems || len(j.After)+len(j.AfterAny) > 0 {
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
	var readers, hitReaders [MaxJobs]int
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
		if j.HitsFrom != "" {
			k, ok := ids[j.HitsFrom]
			if !ok || jobs[k].Op != "search" || jobs[k].Count || jobs[k].Field != nil || jobs[k].Sections {
				return nil, errors.New("hits_from requires a line search job id without count")
			}
			if !validReadHits(j) {
				return nil, errors.New("hits_from accepts a read job with only dependency and 0..256 line context options")
			}
			deps[i] |= 1 << k
			hitReaders[k]++
		}
		if j.InputFrom != "" && (j.Input != "" || !acceptsInput(j.Op)) {
			return nil, errors.New("input_from requires an input consumer without literal input")
		}
	}
	for i, j := range jobs {
		if j.OmitItems && hitReaders[i] == 0 {
			return nil, errors.New("omit_items requires a search consumed by hits_from")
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
			if j.HitsFrom != "" {
				src := results[ids[j.HitsFrom]]
				if src.Failed() && src.Status != "incomplete" {
					skip = true
				}
				j.hits = src.Items
				if j.hits == nil {
					j.hits = []Item{}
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
	for i, j := range jobs {
		if j.HitsFrom != "" && (results[i].Failed() || results[i].Truncated || results[i].ContextOmitted) {
			hitReaders[ids[j.HitsFrom]] = 0
		}
	}
	for i, j := range jobs {
		if j.OmitItems && hitReaders[i] > 0 && !results[i].Failed() && !results[i].Truncated && !results[i].Incomplete && !results[i].ContextOmitted && len(results[i].Items) > 0 {
			results[i].ItemsOmitted = len(results[i].Items)
			results[i].Items = nil
		}
	}
	return results, nil
}

func validReadHits(j Job) bool {
	return j.Op == "read" && j.Path == "" && j.From == 0 && j.To == 0 &&
		j.Before >= 0 && j.Before <= 256 && j.AfterLines >= 0 && j.AfterLines <= 256 &&
		j.Offset == 0 && j.Limit == 0 && j.Glob == "" && !j.Hidden && j.Chars == nil &&
		j.Field == nil && j.Format == "" && len(j.Patterns) == 0 && !j.Regex &&
		!j.IgnoreCase && !j.Count && !j.All && !j.Split && j.Each == nil && !j.SkipInvalid && !j.Sections && len(j.Args) == 0 && j.Input == "" &&
		j.InputFrom == "" && j.TimeoutMS == 0 && !j.Compact && j.Events == "" &&
		!j.OmitItems && !j.OmitText
}
