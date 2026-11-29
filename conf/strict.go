package conf

import (
	"fmt"
	"sort"
	"strings"
)

func strictProblems(s *settings, sch *schema) []Problem {
	if !s.strict {
		return nil
	}
	if s.keys == nil {
		return []Problem{{
			Op:  OpUnknown,
			Msg: "strict mode needs FromMap or the process environment so variables can be listed",
		}}
	}
	if s.fromProcess && s.prefix == "" {
		return []Problem{{
			Op:  OpUnknown,
			Msg: "strict mode requires a prefix when reading the process environment",
		}}
	}
	known := make([]string, 0, len(sch.leaves)*2)
	knownSet := make(map[string]struct{}, len(sch.leaves)*2)
	for _, f := range sch.leaves {
		if f.env == "" {
			continue
		}
		if _, ok := knownSet[f.env]; !ok {
			knownSet[f.env] = struct{}{}
			known = append(known, f.env)
		}
		if f.secret {
			fileKey := f.env + "_FILE"
			if _, ok := knownSet[fileKey]; !ok {
				knownSet[fileKey] = struct{}{}
				known = append(known, fileKey)
			}
		}
	}
	var unknown []string
	for _, key := range s.keys() {
		if _, ok := knownSet[key]; ok {
			continue
		}
		if s.prefix != "" && key != s.prefix && !strings.HasPrefix(key, s.prefix+"_") {
			continue
		}
		unknown = append(unknown, key)
	}
	sort.Strings(unknown)
	ps := make([]Problem, 0, len(unknown))
	for _, key := range unknown {
		msg := "unknown variable"
		if hint := suggest(key, known); hint != "" {
			msg = fmt.Sprintf("unknown variable; did you mean %s?", hint)
		}
		ps = append(ps, Problem{Op: OpUnknown, Env: key, Msg: msg})
	}
	return ps
}

// suggest returns the closest known name within a small edit distance.
func suggest(got string, known []string) string {
	const maxDist = 3
	best := ""
	bestDist := maxDist + 1
	for _, name := range known {
		if abs(len(name)-len(got)) > maxDist {
			continue
		}
		d := levenshtein(got, name, maxDist)
		if d < 0 || d > maxDist {
			continue
		}
		if d < bestDist || (d == bestDist && (best == "" || name < best)) {
			best = name
			bestDist = d
		}
	}
	return best
}

func levenshtein(a, b string, maxDist int) int {
	if a == b {
		return 0
	}
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := cur[j-1] + 1
			sub := prev[j-1] + cost
			cur[j] = del
			if ins < cur[j] {
				cur[j] = ins
			}
			if sub < cur[j] {
				cur[j] = sub
			}
			if cur[j] < rowMin {
				rowMin = cur[j]
			}
		}
		if rowMin > maxDist {
			return -1
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
