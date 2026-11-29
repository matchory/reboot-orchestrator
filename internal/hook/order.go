package hook

import (
	"fmt"
	"slices"
	"strings"
)

// Order sorts the hooks of one phase topologically by the After=/Before=
// edges between them. An edge to a name in known (the hooks and units of
// other phases) or to anything that is not a .hook, such as the units a
// target member's own ordering names, is ignored: systemd orders those. An
// edge to an unknown .hook is an error, as it is most likely a typo.
func Order(hooks []Hook, known map[string]bool) ([]Hook, error) {
	byName := make(map[string]Hook, len(hooks))
	for _, h := range hooks {
		byName[h.Name] = h
	}
	succ := map[string]map[string]bool{}
	indeg := map[string]int{}
	edge := func(from, to string) {
		if succ[from] == nil {
			succ[from] = map[string]bool{}
		}
		if !succ[from][to] {
			succ[from][to] = true
			indeg[to]++
		}
	}
	for _, h := range hooks {
		for _, kind := range []struct {
			key   string
			names []string
			after bool
		}{{"After", h.After, true}, {"Before", h.Before, false}} {
			for _, n := range kind.names {
				if _, ok := byName[n]; !ok {
					if known[n] || !strings.HasSuffix(n, ".hook") {
						continue
					}
					return nil, fmt.Errorf("%s: %s= names unknown %s", h.Name, kind.key, n)
				}
				if kind.after {
					edge(n, h.Name)
				} else {
					edge(h.Name, n)
				}
			}
		}
	}

	var ready []string
	for n := range byName {
		if indeg[n] == 0 {
			ready = append(ready, n)
		}
	}
	out := make([]Hook, 0, len(hooks))
	for len(ready) > 0 {
		slices.Sort(ready)
		n := ready[0]
		ready = ready[1:]
		out = append(out, byName[n])
		for s := range succ[n] {
			if indeg[s]--; indeg[s] == 0 {
				ready = append(ready, s)
			}
		}
	}
	if len(out) < len(byName) {
		return nil, fmt.Errorf("ordering cycle among %s", strings.Join(onCycle(succ, byName, indeg), ", "))
	}
	return out, nil
}

// onCycle returns the unsorted nodes that can reach themselves, leaving out
// nodes that are merely upstream or downstream of a cycle.
func onCycle(succ map[string]map[string]bool, byName map[string]Hook, indeg map[string]int) []string {
	var cyc []string
	for n := range byName {
		if indeg[n] == 0 {
			continue
		}
		seen := map[string]bool{}
		stack := []string{n}
		for len(stack) > 0 && !seen[n] {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for s := range succ[cur] {
				if indeg[s] > 0 && !seen[s] {
					seen[s] = true
					stack = append(stack, s)
				}
			}
		}
		if seen[n] {
			cyc = append(cyc, n)
		}
	}
	slices.Sort(cyc)
	return cyc
}
