package overworld

import (
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
)

type treeLogPlacer func(featurePos, string) bool

func placeTreeBelowTrunk(region *featureRegion, provider any, origin featurePos, trunkType string, r *vanilla.Random, trunks *[]featurePos) {
	points := [4]featurePos{treePos(origin, 0, -1, 0), treePos(origin, 1, -1, 0), treePos(origin, 0, -1, 1), treePos(origin, 1, -1, 1)}
	count := 1
	if trunkType == "giant_trunk_placer" || trunkType == "dark_oak_trunk_placer" || trunkType == "mega_jungle_trunk_placer" {
		count = 4
	}
	for _, p := range points[:count] {
		placement, ok := sampleOptionalBlockState(region, p, provider, r)
		if !ok {
			continue
		}
		state, actor := region.resolveFeatureBlock(placement, p)
		*trunks = append(*trunks, p)
		featureSetNativeBlockFlag19(region, p, state, actor)
	}
}

func treeGiantTrunk(region *featureRegion, trunkOrigin featurePos, height int32, placeLog treeLogPlacer) treeFoliageAttachment {
	placeLogFree := func(p featurePos, axis string) {
		if treeFree(region, p) {
			placeLog(p, axis)
		}
	}
	for y := int32(0); y < height; y++ {
		placeLogFree(treePos(trunkOrigin, 0, y, 0), "")
		if y < height-1 {
			placeLogFree(treePos(trunkOrigin, 1, y, 0), "")
			placeLogFree(treePos(trunkOrigin, 1, y, 1), "")
			placeLogFree(treePos(trunkOrigin, 0, y, 1), "")
		}
	}
	return treeFoliageAttachment{pos: treePos(trunkOrigin, 0, height, 0), doubleTrunk: true}
}

func treeDarkOakTrunk(region *featureRegion, trunkOrigin featurePos, height int32, r *vanilla.Random, placeLog treeLogPlacer) []treeFoliageAttachment {
	dir := treeDirection(r.NextInt(4))
	leanHeight := height - r.NextInt(4)
	leanSteps := int32(2) - r.NextInt(3)
	tx, tz := trunkOrigin.x, trunkOrigin.z
	ey := trunkOrigin.y + height - 1
	for dy := int32(0); dy < height; dy++ {
		if dy >= leanHeight && leanSteps > 0 {
			tx += dir[0]
			tz += dir[1]
			leanSteps--
		}
		p := featurePos{tx, trunkOrigin.y + dy, tz}
		if treeAirOrLeaves(region, p) {
			placeLog(p, "")
			placeLog(treePos(p, 1, 0, 0), "")
			placeLog(treePos(p, 0, 0, 1), "")
			placeLog(treePos(p, 1, 0, 1), "")
		}
	}
	foliageAnchors := []treeFoliageAttachment{{pos: featurePos{tx, ey, tz}, doubleTrunk: true}}
	for ox := int32(-1); ox <= 2; ox++ {
		for oz := int32(-1); oz <= 2; oz++ {
			if (ox < 0 || ox > 1 || oz < 0 || oz > 1) && r.NextInt(3) <= 0 {
				length := r.NextInt(3) + 2
				for by := int32(0); by < length; by++ {
					placeLog(featurePos{trunkOrigin.x + ox, ey - by - 1, trunkOrigin.z + oz}, "")
				}
				foliageAnchors = append(foliageAnchors, treeFoliageAttachment{pos: featurePos{trunkOrigin.x + ox, ey, trunkOrigin.z + oz}})
			}
		}
	}
	return foliageAnchors
}

func treeFancyTrunk(region *featureRegion, trunkOrigin featurePos, height int32, r *vanilla.Random, placeLog treeLogPlacer) []treeFoliageAttachment {
	fancyHeight := height + 2
	trunkHeight := int32(math.Floor(float64(fancyHeight) * .618))
	trunkTop := trunkOrigin.y + trunkHeight
	type branch struct {
		anchor treeFoliageAttachment
		base   int32
	}
	branches := []branch{{treeFoliageAttachment{pos: treePos(trunkOrigin, 0, fancyHeight-5, 0)}, trunkTop}}
	for relativeY := fancyHeight - 5; relativeY >= 0; relativeY-- {
		shape := treeFancyShape(fancyHeight, relativeY)
		if shape < 0 {
			continue
		}
		rad := float64(shape) * (float64(r.NextFloat()) + .328)
		angle := float64(r.NextFloat()*2) * math.Pi
		start := treePos(trunkOrigin, int32(math.Floor(rad*math.Sin(angle)+.5)), relativeY-1, int32(math.Floor(rad*math.Cos(angle)+.5)))
		end := treePos(start, 0, 5, 0)
		if !treeFancyLimb(region, placeLog, start, end, false) {
			continue
		}
		dx, dz := trunkOrigin.x-start.x, trunkOrigin.z-start.z
		branchY := float64(start.y) - math.Sqrt(float64(dx*dx+dz*dz))*.381
		branchTop := trunkTop
		if branchY <= float64(trunkTop) {
			branchTop = int32(branchY)
		}
		base := featurePos{trunkOrigin.x, branchTop, trunkOrigin.z}
		if treeFancyLimb(region, placeLog, base, start, false) {
			branches = append(branches, branch{treeFoliageAttachment{pos: start}, branchTop})
		}
	}
	treeFancyLimb(region, placeLog, trunkOrigin, treePos(trunkOrigin, 0, trunkHeight, 0), true)
	foliageAnchors := make([]treeFoliageAttachment, 0, len(branches))
	for _, branch := range branches {
		if float64(branch.base-trunkOrigin.y) >= float64(fancyHeight)*.2 {
			base := featurePos{trunkOrigin.x, branch.base, trunkOrigin.z}
			if base != branch.anchor.pos {
				treeFancyLimb(region, placeLog, base, branch.anchor.pos, true)
			}
			foliageAnchors = append(foliageAnchors, branch.anchor)
		}
	}
	return foliageAnchors
}

func treeFancyShape(height, y int32) float32 {
	if float32(y) < float32(height)*0.3 {
		return -1
	}
	radius := float32(height) / 2
	adjacent := radius - float32(y)
	distance := float32(math.Sqrt(float64(radius*radius - adjacent*adjacent)))
	if adjacent == 0 {
		distance = radius
	} else if float32(math.Abs(float64(adjacent))) >= radius {
		return 0
	}
	return distance * 0.5
}

func treeFancyLimb(region *featureRegion, placeLog treeLogPlacer, start, end featurePos, doPlace bool) bool {
	if !doPlace && start == end {
		return true
	}
	dx, dy, dz := end.x-start.x, end.y-start.y, end.z-start.z
	steps := max(abs32(dx), max(abs32(dy), abs32(dz)))
	xStep, yStep, zStep := float32(dx)/float32(steps), float32(dy)/float32(steps), float32(dz)/float32(steps)
	for i := int32(0); i <= steps; i++ {
		p := featurePos{start.x + int32(math.Floor(float64(float32(0.5)+float32(i)*xStep))), start.y + int32(math.Floor(float64(float32(0.5)+float32(i)*yStep))), start.z + int32(math.Floor(float64(float32(0.5)+float32(i)*zStep)))}
		if doPlace {
			axis := "y"
			xdiff, zdiff := abs32(p.x-start.x), abs32(p.z-start.z)
			if max(xdiff, zdiff) > 0 {
				if xdiff >= zdiff {
					axis = "x"
				} else {
					axis = "z"
				}
			}
			placeLog(p, axis)
		} else if !treeFree(region, p) {
			return false
		}
	}
	return true
}

func treeUpwardsBranchingTrunk(trunkOrigin featurePos, height int32, trunkPlacer map[string]any, r *vanilla.Random, placeLog treeLogPlacer) []treeFoliageAttachment {
	anchors := make([]treeFoliageAttachment, 0)
	for hp := int32(0); hp < height; hp++ {
		currentHeight := trunkOrigin.y + hp
		logPos := treePos(trunkOrigin, 0, hp, 0)
		if placeLog(logPos, "") && hp < height-1 && r.NextFloat() < treeProbability(trunkPlacer, "place_branch_per_log_probability", 0) {
			dir := treeDirection(r.NextInt(4))
			branchLen := treeInt(trunkPlacer["extra_branch_length"], 0, r)
			branchPos := max(int32(0), branchLen-treeInt(trunkPlacer["extra_branch_length"], 0, r)-1)
			branchSteps := treeInt(trunkPlacer["extra_branch_steps"], 0, r)
			heightAlong := currentHeight + branchPos
			logX, logZ := logPos.x, logPos.z
			idx := branchPos
			for idx < height && branchSteps > 0 {
				if idx >= 1 {
					placeY := currentHeight + idx
					logX += dir[0]
					logZ += dir[1]
					heightAlong = placeY
					p := featurePos{logX, placeY, logZ}
					if placeLog(p, "") {
						heightAlong++
					}
					anchors = append(anchors, treeFoliageAttachment{pos: p})
				}
				idx++
				branchSteps--
			}
			if heightAlong-currentHeight > 1 {
				p := featurePos{logX, heightAlong, logZ}
				anchors = append(anchors, treeFoliageAttachment{pos: p}, treeFoliageAttachment{pos: treePos(p, 0, -2, 0)})
			}
		}
		if hp == height-1 {
			anchors = append(anchors, treeFoliageAttachment{pos: treePos(trunkOrigin, 0, currentHeight-trunkOrigin.y+1, 0)})
		}
	}
	return anchors
}

func treeBendingTrunk(region *featureRegion, trunkOrigin featurePos, height int32, trunkPlacer map[string]any, r *vanilla.Random, dir [2]int32, placeLog treeLogPlacer) []treeFoliageAttachment {
	foliageAnchors := make([]treeFoliageAttachment, 0, height)
	logHeight := height - 1
	pos := trunkOrigin
	minLeaves := treeInt(trunkPlacer["min_height_for_leaves"], 1, r)
	for y := int32(0); y <= logHeight; y++ {
		if y+1 >= logHeight+r.NextInt(2) {
			pos.x += dir[0]
			pos.z += dir[1]
		}
		if treeReplaceable(region, pos) {
			placeLog(pos, "")
		}
		if y >= minLeaves {
			foliageAnchors = append(foliageAnchors, treeFoliageAttachment{pos: pos})
		}
		pos.y++
	}
	length := treeInt(trunkPlacer["bend_length"], 0, r)
	for y := int32(0); y <= length; y++ {
		if treeReplaceable(region, pos) {
			placeLog(pos, "")
		}
		foliageAnchors = append(foliageAnchors, treeFoliageAttachment{pos: pos})
		pos.x += dir[0]
		pos.z += dir[1]
	}
	return foliageAnchors
}

func treeForkingTrunk(trunkOrigin featurePos, height int32, r *vanilla.Random, placeLog treeLogPlacer) []treeFoliageAttachment {
	var foliageAnchors []treeFoliageAttachment
	leanDir := treeDirection(r.NextInt(4))
	leanHeight := height - r.NextInt(4) - 1
	leanSteps := int32(3) - r.NextInt(3)
	tx, tz := trunkOrigin.x, trunkOrigin.z
	ey := int32(0)
	hasEy := false
	for yo := int32(0); yo < height; yo++ {
		yy := trunkOrigin.y + yo
		if yo >= leanHeight && leanSteps > 0 {
			tx += leanDir[0]
			tz += leanDir[1]
			leanSteps--
		}
		if placeLog(featurePos{tx, yy, tz}, "") {
			ey = yy + 1
			hasEy = true
		}
	}
	if hasEy {
		foliageAnchors = append(foliageAnchors, treeFoliageAttachment{pos: featurePos{tx, ey, tz}, radiusOffset: 1})
	}
	tx, tz = trunkOrigin.x, trunkOrigin.z
	branchDir := treeDirection(r.NextInt(4))
	if branchDir != leanDir {
		branchPos := leanHeight - r.NextInt(2) - 1
		branchSteps := int32(1) + r.NextInt(3)
		hasEy = false
		yo := branchPos
		for yo < height && branchSteps > 0 {
			if yo >= 1 {
				yy := trunkOrigin.y + yo
				tx += branchDir[0]
				tz += branchDir[1]
				if placeLog(featurePos{tx, yy, tz}, "") {
					ey = yy + 1
					hasEy = true
				}
			}
			yo++
			branchSteps--
		}
		if hasEy {
			foliageAnchors = append(foliageAnchors, treeFoliageAttachment{pos: featurePos{tx, ey, tz}})
		}
	}
	return foliageAnchors
}

func treePoplarTrunk(trunkOrigin featurePos, height int32, trunkPlacer map[string]any, r *vanilla.Random, placeLog treeLogPlacer) []treeFoliageAttachment {
	branchHeight := height - treeInt(trunkPlacer["trunk_height_above_branches"], 0, r)
	for y := int32(0); y < height; y++ {
		placeLog(treePos(trunkOrigin, 0, y, 0), "")
		dirs := treeShuffleDirections(r)
		if branchHeight-1 == y {
			branches := treeInt(trunkPlacer["branch_amount"], 0, r)
			for i := int32(0); i < branches; i++ {
				dir := dirs[i]
				axis := "z"
				if dir[0] != 0 {
					axis = "x"
				}
				placeLog(treePos(trunkOrigin, dir[0], y, dir[1]), axis)
			}
		}
	}
	foliageAnchors := []treeFoliageAttachment{{pos: treePos(trunkOrigin, 0, branchHeight, 0)}}
	return foliageAnchors
}

func treeMegaJungleTrunk(region *featureRegion, trunkOrigin featurePos, height int32, r *vanilla.Random, placeLog treeLogPlacer) []treeFoliageAttachment {
	foliageAnchors := []treeFoliageAttachment{treeGiantTrunk(region, trunkOrigin, height, placeLog)}
	for bh := height - 2 - r.NextInt(4); bh > height/2; bh -= 2 + r.NextInt(4) {
		angle := r.NextFloat() * float32(math.Pi*2)
		bx, bz := int32(0), int32(0)
		for b := int32(0); b < 5; b++ {
			bx = int32(float32(1.5) + vanilla.Cos(float64(angle))*float32(b))
			bz = int32(float32(1.5) + vanilla.Sin(float64(angle))*float32(b))
			placeLog(treePos(trunkOrigin, bx, bh-3+b/2, bz), "")
		}
		foliageAnchors = append(foliageAnchors, treeFoliageAttachment{pos: treePos(trunkOrigin, bx, bh, bz), radiusOffset: -2})
	}
	return foliageAnchors
}

func treeCherryTrunk(trunkOrigin featurePos, height int32, trunkPlacer map[string]any, r *vanilla.Random, placeLog treeLogPlacer) []treeFoliageAttachment {
	foliageAnchors := make([]treeFoliageAttachment, 0, 3)
	firstOffset := max(int32(0), height-1+treeSampleUniform(trunkPlacer["branch_start_offset_from_top"], r))
	startProvider := treeMap(trunkPlacer["branch_start_offset_from_top"])
	secondMin := int32(featureNumber(startProvider["min_inclusive"]))
	secondMax := int32(featureNumber(startProvider["max_inclusive"])) - 1
	secondOffset := max(int32(0), height-1+secondMin+r.NextInt(secondMax-secondMin+1))
	if secondOffset >= firstOffset {
		secondOffset++
	}
	branchCount := treeInt(trunkPlacer["branch_count"], 1, r)
	middle := branchCount == 3
	bothSides := branchCount >= 2
	trunkHeight := firstOffset + 1
	if bothSides {
		trunkHeight = max(firstOffset, secondOffset) + 1
	}
	if middle {
		trunkHeight = height
	}
	for y := int32(0); y < trunkHeight; y++ {
		placeLog(treePos(trunkOrigin, 0, y, 0), "")
	}
	if middle {
		foliageAnchors = append(foliageAnchors, treeFoliageAttachment{pos: treePos(trunkOrigin, 0, trunkHeight, 0)})
	}
	dir := treeDirection(r.NextInt(4))
	foliageAnchors = append(foliageAnchors, treeCherryBranch(trunkOrigin, height, trunkHeight, firstOffset, firstOffset < trunkHeight-1, dir, trunkPlacer, r, placeLog))
	if bothSides {
		opposite := [2]int32{-dir[0], -dir[1]}
		foliageAnchors = append(foliageAnchors, treeCherryBranch(trunkOrigin, height, trunkHeight, secondOffset, secondOffset < trunkHeight-1, opposite, trunkPlacer, r, placeLog))
	}
	return foliageAnchors
}

func treeSampleUniform(raw any, r *vanilla.Random) int32 {
	m := treeMap(raw)
	minValue := int32(featureNumber(m["min_inclusive"]))
	maxValue := int32(featureNumber(m["max_inclusive"]))
	return minValue + r.NextInt(maxValue-minValue+1)
}

func treeCherryBranch(origin featurePos, height, trunkHeight, offset int32, middleContinues bool, dir [2]int32, placer map[string]any, r *vanilla.Random, placeLog treeLogPlacer) treeFoliageAttachment {
	endOffset := height - 1 + treeInt(placer["branch_end_offset_from_top"], 0, r)
	extend := middleContinues || endOffset < offset
	distance := treeInt(placer["branch_horizontal_length"], 0, r)
	if extend {
		distance++
	}
	end := featurePos{origin.x + dir[0]*distance, origin.y + endOffset, origin.z + dir[1]*distance}
	steps := int32(1)
	if extend {
		steps = 2
	}
	pos := treePos(origin, 0, offset, 0)
	axis := "z"
	if dir[0] != 0 {
		axis = "x"
	}
	for i := int32(0); i < steps; i++ {
		pos.x += dir[0]
		pos.z += dir[1]
		placeLog(pos, axis)
	}
	vertical := int32(1)
	if end.y < pos.y {
		vertical = -1
	}
	for {
		horiz := (dir[0] != 0 && (end.x-pos.x)*dir[0] > 0) || (dir[1] != 0 && (end.z-pos.z)*dir[1] > 0)
		vert := pos.y != end.y
		if !horiz && !vert {
			return treeFoliageAttachment{pos: treePos(end, 0, 1, 0)}
		}
		distance := abs32(end.x-pos.x) + abs32(end.y-pos.y) + abs32(end.z-pos.z)
		chance := float32(abs32(end.y-pos.y)) / float32(distance)
		switch {
		case r.NextFloat() < chance && vert:
			pos.y += vertical
			placeLog(pos, "")
		case horiz:
			pos.x += dir[0]
			pos.z += dir[1]
			placeLog(pos, axis)
		case vert:
			pos.y += vertical
			placeLog(pos, "")
		}
	}
}

func treeShuffleDirections(r *vanilla.Random) [][2]int32 {
	all := [][3]int32{{0, -1, 0}, {0, 1, 0}, {0, 0, -1}, {0, 0, 1}, {-1, 0, 0}, {1, 0, 0}}
	for i := len(all) - 1; i > 0; i-- {
		j := int(r.NextInt(int32(i + 1)))
		all[i], all[j] = all[j], all[i]
	}
	out := make([][2]int32, 0, 4)
	for _, d := range all {
		if d[1] == 0 {
			out = append(out, [2]int32{d[0], d[2]})
		}
	}
	return out
}
