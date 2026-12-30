package planvalidate

import "slices"

// Trace includes one shortest recorded route per matching selection. Prefer
// runtime routes, even if a historical build route would be shorter.
type Trace struct {
	Needs  []Edge   `json:"needs"`
	Routes [][]Edge `json:"routes"`
	Cycles []string `json:"cycle_neighbors,omitempty"`
}

func reversePaths(in map[string][]Edge, target string, build bool) map[string]Edge {
	next := map[string]Edge{target: {}}
	queue := []string{target}
	for i := 0; i < len(queue); i++ {
		for _, e := range in[queue[i]] {
			if _, seen := next[e.From]; seen || !build && mergeTimeDependency(e.Class) {
				continue
			}
			next[e.From] = e
			queue = append(queue, e.From)
		}
	}
	return next
}

func (g installedGraph) trace(roots []Edge, in map[string][]Edge, id string) *Trace {
	r := &Trace{Needs: g.edges[id], Routes: [][]Edge{}}
	all := reversePaths(in, id, true)
	runtime := reversePaths(in, id, false)
	for _, root := range roots {
		if _, ok := all[root.To]; !ok {
			continue
		}
		path := []Edge{root}
		next := all
		if _, ok := runtime[root.To]; ok {
			next = runtime
		}
		for at := root.To; at != id; {
			e := next[at]
			path = append(path, e)
			at = e.To
		}
		r.Routes = append(r.Routes, path)
	}
	// A direct neighbor is in a cycle only if there is also a return path.
	forward := g.paths([]Edge{{To: id}}, true)
	for _, e := range r.Needs {
		if _, ok := all[e.To]; ok {
			r.Cycles = append(r.Cycles, e.To)
		}
	}
	for _, e := range in[id] {
		if _, ok := forward[e.From]; ok {
			r.Cycles = append(r.Cycles, e.From)
		}
	}
	slices.Sort(r.Cycles)
	r.Cycles = slices.Compact(r.Cycles)
	return r
}
