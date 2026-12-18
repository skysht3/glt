package core

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkSearchEvidence(b *testing.B) {
	for _, tc := range []struct {
		name   string
		sample string
	}{
		{"short", strings.Repeat("先頭\n判断\n末尾\n", 1000)},
		{"late", `{"text":"` + strings.Repeat("前", 50000) + "判断" + strings.Repeat("後", 5000) + `"}` + "\n"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			e := fixture(b, map[string]string{"sample": tc.sample}, DefaultBudget)
			jobs := []Job{{Op: "search", Path: "sample", Patterns: []string{"判断"}}}
			ctx := b.Context()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				r, err := e.Run(ctx, jobs)
				if err != nil || r[0].Failed() || len(r[0].Items) == 0 {
					b.Fatal(fmt.Sprint(err, r[0].Status))
				}
			}
		})
	}
}
