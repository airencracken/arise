package resolve

// planPrecedence answers whether one action must commit before another. A
// large plan asks this for every dependency edge, so walk the prerequisite
// graph once and keep each action's full set of ancestors.
type planPrecedence struct {
	words     int
	ancestors []uint64
}

func newPlanPrecedence(actions []PkgAction, pos map[string]int) *planPrecedence {
	p := &planPrecedence{words: (len(actions) + 63) / 64}
	p.ancestors = make([]uint64, p.words*len(actions))
	for i := range actions {
		row := p.row(i)
		for _, id := range actions[i].Prerequisites {
			// Only a real barrier counts. Ignore unknown and misplaced waits.
			j, ok := pos[id]
			if !ok || j >= i {
				continue
			}
			row[j/64] |= 1 << (j % 64)
			for w, bits := range p.row(j) {
				row[w] |= bits
			}
		}
	}
	return p
}

func (p *planPrecedence) row(i int) []uint64 { return p.ancestors[i*p.words : (i+1)*p.words] }

// precedes reports whether before is an ancestor of after.
func (p *planPrecedence) precedes(before, after int) bool {
	return before < after && p.row(after)[before/64]&(1<<(before%64)) != 0
}
