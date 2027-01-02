package end

type endCityBuilder struct {
	shipCreated bool
}

type endCityGenFunc func(b *endCityBuilder, g *End, depth int, parent *endCityPiece, offset *endCityPos, out *[]*endCityPiece, r *endRand) bool

func (b *endCityBuilder) recursiveChildren(g *End, gen endCityGenFunc, depth int, parent *endCityPiece, offset *endCityPos, pieces *[]*endCityPiece, r *endRand) bool {
	if depth > 8 {
		return false
	}
	local := make([]*endCityPiece, 0, 8)
	if !gen(b, g, depth, parent, offset, &local, r) {
		return false
	}

	// Draw once for the group, even if a collision later rejects it.
	ct := int(r.Int32())
	for _, p := range local {
		p.componentType = ct
		inter := endCityFindIntersecting(*pieces, p.bb)
		if inter != nil && inter.componentType != parent.componentType {
			return false
		}
	}
	*pieces = append(*pieces, local...)
	return true
}

func endCityHouseTowerGenerator(b *endCityBuilder, g *End, depth int, parent *endCityPiece, offset *endCityPos, out *[]*endCityPiece, r *endRand) bool {
	if depth > 8 {
		return false
	}
	attach := endCityPos{}
	if offset != nil {
		attach = *offset
	}

	rotation := parent.rot
	base, err := g.addEndCityPiece(parent, attach, "base_floor", rotation, true)
	if err != nil {
		return false
	}
	*out = append(*out, base)
	current := base

	switch int(r.Intn(3)) {
	case 0:
		roof, err := g.addEndCityPiece(current, endCityPos{-1, 4, -1}, "base_roof", rotation, true)
		if err != nil {
			return false
		}
		*out = append(*out, roof)
	case 1:
		second, err := g.addEndCityPiece(current, endCityPos{-1, 0, -1}, "second_floor_2", rotation, false)
		if err != nil {
			return false
		}
		*out = append(*out, second)
		current = second
		roof, err := g.addEndCityPiece(current, endCityPos{-1, 8, -1}, "second_roof", rotation, false)
		if err != nil {
			return false
		}
		*out = append(*out, roof)
		current = roof
		b.recursiveChildren(g, endCityTowerGenerator, depth+1, current, nil, out, r)
	case 2:
		second, err := g.addEndCityPiece(current, endCityPos{-1, 0, -1}, "second_floor_2", rotation, false)
		if err != nil {
			return false
		}
		*out = append(*out, second)
		current = second
		third, err := g.addEndCityPiece(current, endCityPos{-1, 4, -1}, "third_floor_2", rotation, false)
		if err != nil {
			return false
		}
		*out = append(*out, third)
		current = third
		roof, err := g.addEndCityPiece(current, endCityPos{-1, 8, -1}, "third_roof", rotation, true)
		if err != nil {
			return false
		}
		*out = append(*out, roof)
		current = roof
		b.recursiveChildren(g, endCityTowerGenerator, depth+1, current, nil, out, r)
	}

	return true
}

var endCityTowerBridges = []struct {
	rot endCityRotation
	pos endCityPos
}{
	{endCityRotNone, endCityPos{1, -1, 0}},
	{endCityRotClockwise90, endCityPos{6, -1, 1}},
	{endCityRotCounterClockwise90, endCityPos{0, -1, 5}},
	{endCityRotClockwise180, endCityPos{5, -1, 6}},
}

func endCityTowerGenerator(b *endCityBuilder, g *End, depth int, parent *endCityPiece, _ *endCityPos, out *[]*endCityPiece, r *endRand) bool {
	rotation := parent.rot

	baseOffset := endCityPos{3 + int(r.Intn(2)), -3, 3 + int(r.Intn(2))}
	base, err := g.addEndCityPiece(parent, baseOffset, "tower_base", rotation, true)
	if err != nil {
		return false
	}
	*out = append(*out, base)

	current := base
	piece, err := g.addEndCityPiece(current, endCityPos{0, 7, 0}, "tower_piece", rotation, true)
	if err != nil {
		return false
	}
	*out = append(*out, piece)
	current = piece

	var bridgeAnchor *endCityPiece
	if r.Intn(3) == 0 {
		bridgeAnchor = current
	}
	count := 1 + int(r.Intn(3))
	for i := 0; i < count; i++ {
		next, err := g.addEndCityPiece(current, endCityPos{0, 4, 0}, "tower_piece", rotation, true)
		if err != nil {
			return false
		}
		*out = append(*out, next)
		current = next

		if i < count-1 && r.Bool() {
			bridgeAnchor = current
		}
	}

	if bridgeAnchor != nil {
		for _, t := range endCityTowerBridges {
			if !r.Bool() {
				continue
			}
			bridgeEnd, err := g.addEndCityPiece(bridgeAnchor, t.pos, "bridge_end", rotation.add(t.rot), true)
			if err != nil {
				return false
			}
			*out = append(*out, bridgeEnd)
			b.recursiveChildren(g, endCityTowerBridgeGenerator, depth+1, bridgeEnd, nil, out, r)
		}

		top, err := g.addEndCityPiece(current, endCityPos{-1, 4, -1}, "tower_top", rotation, true)
		if err != nil {
			return false
		}
		*out = append(*out, top)
		return true
	}

	if depth != 7 {
		return b.recursiveChildren(g, endCityFatTowerGenerator, depth+1, current, nil, out, r)
	}
	top, err := g.addEndCityPiece(current, endCityPos{-1, 4, -1}, "tower_top", rotation, true)
	if err != nil {
		return false
	}
	*out = append(*out, top)
	return true
}

func endCityTowerBridgeGenerator(b *endCityBuilder, g *End, depth int, parent *endCityPiece, _ *endCityPos, out *[]*endCityPiece, r *endRand) bool {
	rotation := parent.rot
	count := int(r.Intn(4)) + 1

	bridge, err := g.addEndCityPiece(parent, endCityPos{0, 0, -4}, "bridge_piece", rotation, true)
	if err != nil {
		return false
	}
	bridge.componentType = -1
	*out = append(*out, bridge)

	current := bridge
	yOffset := 0

	for i := 0; i < count; i++ {
		if r.Bool() {
			next, err := g.addEndCityPiece(current, endCityPos{0, yOffset, -4}, "bridge_piece", rotation, true)
			if err != nil {
				return false
			}
			*out = append(*out, next)
			current = next
			yOffset = 0
			continue
		}

		if r.Bool() {
			next, err := g.addEndCityPiece(current, endCityPos{0, yOffset, -4}, "bridge_steep_stairs", rotation, true)
			if err != nil {
				return false
			}
			*out = append(*out, next)
			current = next
		} else {
			next, err := g.addEndCityPiece(current, endCityPos{0, yOffset, -8}, "bridge_gentle_stairs", rotation, true)
			if err != nil {
				return false
			}
			*out = append(*out, next)
			current = next
		}
		yOffset = 4
	}

	if !b.shipCreated && int(r.Intn(int32(10-depth))) == 0 {
		offset := endCityPos{-8 + int(r.Intn(8)), yOffset, -70 + int(r.Intn(10))}
		ship, err := g.addEndCityPiece(current, offset, "ship", rotation, true)
		if err != nil {
			return false
		}
		*out = append(*out, ship)
		b.shipCreated = true
	} else {
		houseOffset := endCityPos{-3, yOffset + 1, -11}
		if !b.recursiveChildren(g, endCityHouseTowerGenerator, depth+1, current, &houseOffset, out, r) {
			return false
		}
	}

	end, err := g.addEndCityPiece(current, endCityPos{4, yOffset, 0}, "bridge_end", rotation.add(endCityRotClockwise180), true)
	if err != nil {
		return false
	}
	end.componentType = -1
	*out = append(*out, end)
	return true
}

var endCityFatTowerBridges = []struct {
	rot endCityRotation
	pos endCityPos
}{
	{endCityRotNone, endCityPos{4, -1, 0}},
	{endCityRotClockwise90, endCityPos{12, -1, 4}},
	{endCityRotCounterClockwise90, endCityPos{0, -1, 8}},
	{endCityRotClockwise180, endCityPos{8, -1, 12}},
}

func endCityFatTowerGenerator(b *endCityBuilder, g *End, depth int, parent *endCityPiece, _ *endCityPos, out *[]*endCityPiece, r *endRand) bool {
	rotation := parent.rot

	base, err := g.addEndCityPiece(parent, endCityPos{-3, 4, -3}, "fat_tower_base", rotation, true)
	if err != nil {
		return false
	}
	*out = append(*out, base)
	current := base

	middle, err := g.addEndCityPiece(current, endCityPos{0, 4, 0}, "fat_tower_middle", rotation, true)
	if err != nil {
		return false
	}
	*out = append(*out, middle)
	current = middle

	for i := 0; i < 2 && r.Intn(3) != 0; i++ {
		next, err := g.addEndCityPiece(current, endCityPos{0, 8, 0}, "fat_tower_middle", rotation, true)
		if err != nil {
			return false
		}
		*out = append(*out, next)
		current = next

		for _, t := range endCityFatTowerBridges {
			if !r.Bool() {
				continue
			}
			bridgeEnd, err := g.addEndCityPiece(current, t.pos, "bridge_end", rotation.add(t.rot), true)
			if err != nil {
				return false
			}
			*out = append(*out, bridgeEnd)
			b.recursiveChildren(g, endCityTowerBridgeGenerator, depth+1, bridgeEnd, nil, out, r)
		}
	}

	top, err := g.addEndCityPiece(current, endCityPos{-2, 8, -2}, "fat_tower_top", rotation, true)
	if err != nil {
		return false
	}
	*out = append(*out, top)
	return true
}
