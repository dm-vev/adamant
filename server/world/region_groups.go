package world

import "slices"

// regionsOf groups the columns ticking actively passed, kept in the order
// passed, into regions far enough apart to tick at once.
func regionsOf(refs []columnRef) [][]columnRef {
	if len(refs) == 0 {
		return nil
	}
	if oneCell(refs) {
		return [][]columnRef{slices.Clone(refs)}
	}
	cells := make(map[regionCellPos]int, len(refs)/4+1)
	order := make([]regionCellPos, 0, len(refs))
	for _, ref := range refs {
		c := regionCellOf(ref.pos)
		if _, ok := cells[c]; !ok {
			cells[c] = len(order)
			order = append(order, c)
		}
	}
	parent := make([]int, len(order))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	groups := len(order)
	union := func(i, j int) {
		if a, b := find(i), find(j); a != b {
			parent[max(a, b)] = min(a, b)
			groups--
		}
	}
	// All cells are indexed already. Visit each neighbouring pair once,
	// including both diagonals, regardless of the input order.
	for i, c := range order {
		for _, d := range [...]regionCellPos{{0, 1}, {1, -1}, {1, 0}, {1, 1}} {
			if j, ok := cells[regionCellPos{c[0] + d[0], c[1] + d[1]}]; ok {
				union(i, j)
			}
		}
	}
	if groups == 1 {
		return [][]columnRef{slices.Clone(refs)}
	}
	// The root is the first cell seen in its group. Number the roots in
	// that order and count the columns each group will hold.
	groupOf := make([]int, len(order))
	next := 0
	for i, root := range parent {
		if i == root {
			groupOf[i] = next
			next++
		}
	}
	indices := make([]int, len(refs))
	counts := make([]int, groups)
	for i, ref := range refs {
		g := groupOf[find(cells[regionCellOf(ref.pos)])]
		indices[i] = g
		counts[g]++
	}
	// Limit each slice's capacity so appending to one cannot affect another.
	out := make([][]columnRef, groups)
	columns := make([]columnRef, len(refs))
	for i, n := range counts {
		out[i], columns = columns[:0:n], columns[n:]
	}
	for i, g := range indices {
		out[g] = append(out[g], refs[i])
	}
	return out
}

// regionPhasesOf groups the columns ticking actively passed into regions
// ticking at once, in phases ticking one after another, so that the tick
// takes as little time as it may with the workers passed.
//
// The regions regionsOf makes may tick in any phase. A region of more than
// one cell may instead be split into its cells, which then tick in the
// phase of their colour on a checkerboard of two by two cells: cells of one
// colour are never next to each other, so that the columns they own never
// meet. Splitting lets a crowded part of a world tick on several workers,
// but puts the cells of a region in up to four phases, which costs more than
// it gains if other regions keep the workers busy. Each choice is weighed by
// the entities of the regions of each phase: a phase lasts as long as its
// region with the most entities, or as its entities shared by the workers.
func regionPhasesOf(refs []columnRef, workers int) [][][]columnRef {
	groups := regionsOf(refs)
	entities := func(refs []columnRef) int {
		n := 0
		for _, ref := range refs {
			if ref.col != nil {
				n += len(ref.col.Entities)
			}
		}
		return n
	}
	heaviest, multi := -1, false
	for i, g := range groups {
		if !oneCell(g) {
			multi = true
			if heaviest < 0 || entities(g) > entities(groups[heaviest]) {
				heaviest = i
			}
		}
	}
	plan := func(split func(i int) bool) ([][][]columnRef, int) {
		var phases [4][][]columnRef
		var longest, total [4]int
		add := func(p int, refs []columnRef) {
			n := entities(refs)
			phases[p] = append(phases[p], refs)
			longest[p], total[p] = max(longest[p], n), total[p]+n
		}
		var whole [][]columnRef
		for i, g := range groups {
			if !split(i) {
				whole = append(whole, g)
				continue
			}
			for _, cell := range cellsOf(g) {
				c := regionCellOf(cell[0].pos)
				add(int(c[0]&1)|int(c[1]&1)<<1, cell)
			}
		}
		// The regions left whole go, the largest first, where they lengthen
		// the phases least.
		slices.SortStableFunc(whole, func(a, b []columnRef) int { return entities(b) - entities(a) })
		cost := func(longest, total int) int { return max(longest, (total+workers-1)/workers) }
		for _, g := range whole {
			n, best, bestGrowth := entities(g), 0, -1
			for p := range phases {
				if growth := cost(max(longest[p], n), total[p]+n) - cost(longest[p], total[p]); bestGrowth < 0 || growth < bestGrowth {
					best, bestGrowth = p, growth
				}
			}
			add(best, g)
		}
		var out [][][]columnRef
		took := 0
		for p, regions := range phases {
			if len(regions) > 0 {
				out = append(out, regions)
				took += cost(longest[p], total[p])
			}
		}
		return out, took
	}
	best, took := plan(func(int) bool { return false })
	if !multi {
		return best
	}
	for _, split := range []func(i int) bool{
		func(i int) bool { return i == heaviest },
		func(i int) bool { return !oneCell(groups[i]) },
	} {
		if phases, t := plan(split); t < took {
			best, took = phases, t
		}
	}
	return best
}

// oneCell reports whether the columns passed lie in one cell.
func oneCell(refs []columnRef) bool {
	for _, ref := range refs[1:] {
		if regionCellOf(ref.pos) != regionCellOf(refs[0].pos) {
			return false
		}
	}
	return true
}

// cellsOf groups the columns passed by cell, kept in the order passed.
func cellsOf(refs []columnRef) [][]columnRef {
	index := make(map[regionCellPos]int)
	var out [][]columnRef
	for _, ref := range refs {
		c := regionCellOf(ref.pos)
		i, ok := index[c]
		if !ok {
			i = len(out)
			index[c] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], ref)
	}
	return out
}
