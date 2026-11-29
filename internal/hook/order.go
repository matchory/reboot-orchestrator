package hook

import (
	"fmt"
	"slices"
	"strings"
)

// Order sorts the hooks of one phase topologically; known holds the names of
// hooks and units of other phases, whose edges are ignored.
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
					if known[n] {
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
		var stuck []string
		for n := range byName {
			if indeg[n] > 0 {
				stuck = append(stuck, n)
			}
		}
		slices.Sort(stuck)
		return nil, fmt.Errorf("ordering cycle among %s", strings.Join(stuck, ", "))
	}
	return out, nil
}
