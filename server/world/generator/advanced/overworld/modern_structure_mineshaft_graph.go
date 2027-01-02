package overworld

import (
	"fmt"

	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func buildModernMineshaft(in modernStructureBuildInput) (modernStructureStart, bool, error) {
	if in.random == nil || in.source == nil {
		return modernStructureStart{}, false, fmt.Errorf("mineshaft requires structure random and world source")
	}
	if allowed, err := structureColumnBiomeAllowed(in.source, in.config, in.chunkX*16+8, in.chunkZ*16); err != nil || !allowed {
		return modernStructureStart{}, false, err
	}
	in.random.NextDouble() // Java MineshaftStructure consumes this before room generation.
	wood, _ := in.config["mineshaft_type"].(string)
	if wood != "mesa" {
		wood = "normal"
	}
	x, z := in.chunkX*16+2, in.chunkZ*16+2
	g := mineGraph{r: in.random, wood: wood, origin: [3]int32{x, 50, z}}
	room := minePiece{kind: "room", wood: wood, box: mbox(x, 50, z, x+7+int32(in.random.NextInt(6)), 54+int32(in.random.NextInt(6)), z+7+int32(in.random.NextInt(6)))}
	g.add(room)
	g.branch(room, 0)
	// Java moves normal shafts below sea level; mesa shafts float between sea level and raw surface.
	center := emptyStructureBox()
	for _, p := range g.pieces {
		center = unionStructureBox(center, p.box)
	}
	shift := int32(0)
	if wood == "mesa" {
		cx := center.Min[0] + (center.Max[0]-center.Min[0]+1)/2
		cy := center.Min[1] + (center.Max[1]-center.Min[1]+1)/2
		cz := center.Min[2] + (center.Max[2]-center.Min[2]+1)/2
		surface := in.source.BaseHeight(cx, cz, false)
		target := in.source.SeaLevel()
		if surface > target {
			target += in.random.NextInt(surface - target + 1)
		}
		shift = target - cy
	} else {
		span := center.Max[1] - center.Min[1] + 1
		y1 := span + modernMinY + 1
		maxY := in.source.SeaLevel() - 10
		if y1 < maxY {
			y1 += in.random.NextInt(maxY - y1)
		}
		shift = y1 - center.Max[1]
	}
	// MineshaftStructure's stub sits at the chunk's middle X and minimum Z,
	// 50 plus the shift; its biome decides between the normal and mesa shafts.
	if allowed, err := structureStubBiomeAllowed(in.source, in.config, in.chunkX*16+8, 50+shift, in.chunkZ*16); err != nil || !allowed {
		return modernStructureStart{}, false, err
	}
	for i := range g.pieces {
		g.pieces[i].box.Min[1] += shift
		g.pieces[i].box.Max[1] += shift
		for j := range g.pieces[i].entrances {
			g.pieces[i].entrances[j].Min[1] += shift
			g.pieces[i].entrances[j].Max[1] += shift
		}
	}
	center = emptyStructureBox()
	pieces := make([]modernStructurePiece, len(g.pieces))
	rigid := make([]structure.RigidPiece, len(g.pieces))
	for i, p := range g.pieces {
		center = unionStructureBox(center, p.box)
		pieces[i] = p
		rigid[i] = structure.RigidPiece{Bounds: p.box, Adjustment: structure.TerrainNone}
	}
	return modernStructureStart{name: in.name, pieces: pieces, rigid: rigid, box: center, terrain: structure.TerrainNone}, true, nil
}

func (g *mineGraph) add(p minePiece) bool {
	for _, b := range g.boxes {
		if boxesOverlap(b, p.box) {
			return false
		}
	}
	g.pieces = append(g.pieces, p)
	g.boxes = append(g.boxes, p.box)
	return true
}

func boxesOverlap(a, b structure.Box) bool {
	for i := range 3 {
		if a.Max[i] < b.Min[i] || b.Max[i] < a.Min[i] {
			return false
		}
	}
	return true
}

func (g *mineGraph) child(x, y, z int32, dir string, depth int) {
	if depth > 9 || abs32(x-g.origin[0]) > 80 || abs32(z-g.origin[2]) > 80 {
		return
	}
	selection := g.r.NextInt(100)
	p := minePiece{wood: g.wood, facing: dir, depth: depth}
	var box structure.Box
	switch {
	case selection >= 80:
		height := int32(2)
		if g.r.NextInt(4) == 0 {
			height = 6
		}
		p.kind = "crossing"
		switch dir {
		case "north":
			box = mbox(x-1, y, z-4, x+3, y+height, z)
		case "south":
			box = mbox(x-1, y, z, x+3, y+height, z+4)
		case "west":
			box = mbox(x-4, y, z-1, x, y+height, z+3)
		default:
			box = mbox(x, y, z-1, x+4, y+height, z+3)
		}
		if !g.canAdd(box) {
			return
		}
	case selection >= 70:
		p.kind = "stairs"
		switch dir {
		case "north":
			box = mbox(x, y-5, z-8, x+2, y+2, z)
		case "south":
			box = mbox(x, y-5, z, x+2, y+2, z+8)
		case "west":
			box = mbox(x-8, y-5, z, x, y+2, z+2)
		default:
			box = mbox(x, y-5, z, x+8, y+2, z+2)
		}
		if !g.canAdd(box) {
			return
		}
	default:
		p.kind = "corridor"
		length := g.r.NextInt(3) + 2
		for ; length > 0; length-- {
			n := length * 5
			switch dir {
			case "north":
				box = mbox(x, y, z-(n-1), x+2, y+2, z)
			case "south":
				box = mbox(x, y, z, x+2, y+2, z+n-1)
			case "west":
				box = mbox(x-(n-1), y, z, x, y+2, z+2)
			default:
				box = mbox(x, y, z, x+n-1, y+2, z+2)
			}
			if g.canAdd(box) {
				break
			}
		}
		if length == 0 {
			return
		}
		p.sections = int(max32(box.Max[0]-box.Min[0]+1, box.Max[2]-box.Min[2]+1) / 5)
		p.rails = g.r.NextInt(3) == 0
		p.spider = !p.rails && g.r.NextInt(23) == 0
	}
	p.box = box
	if !g.add(p) {
		return
	}
	g.branch(p, depth)
}

func (g *mineGraph) canAdd(box structure.Box) bool {
	for _, other := range g.boxes {
		if boxesOverlap(other, box) {
			return false
		}
	}
	return true
}

func mbox(x0, y0, z0, x1, y1, z1 int32) structure.Box {
	return structure.Box{Min: [3]int32{x0, y0, z0}, Max: [3]int32{x1, y1, z1}}
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func max32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

func min32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}
