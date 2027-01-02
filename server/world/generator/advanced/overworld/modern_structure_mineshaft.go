package overworld

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

func init() { registerModernStructureBuilder("mineshaft", buildModernMineshaft) }

type minePiece struct {
	box                structure.Box
	kind, facing, wood string
	sections           int
	rails, spider      bool
	depth              int
	entrances          []structure.Box
}

func (p minePiece) Bounds() structure.Box { return p.box }
func (p minePiece) Place(clip structure.Bounds, env structure.ProcessorEnvironment) (structure.Placement, error) {
	if mineInvalid(p, clip, env) {
		return structure.Placement{}, nil
	}
	out := structure.Placement{}
	journal := newJournalStructureWorld(env, clip, &out)
	put := func(x, y, z int32, name string, props map[string]any) {
		if !mineCanBeReplaced(journal, p.wood, x, y, z) {
			return
		}
		state := mineTransformState(p.facing, world.BlockState{Name: "minecraft:" + name, Properties: props})
		if journal.set(x, y, z, state) && (name == "oak_fence" || name == "dark_oak_fence" || name == "torch" || name == "wall_torch") {
			out.PostProcessing = append(out.PostProcessing, cube.Pos{int(x), int(y), int(z)})
		}
	}
	plank, log, fence := "oak_planks", "oak_log", "oak_fence"
	if p.wood == "mesa" {
		plank, log, fence = "dark_oak_planks", "dark_oak_log", "dark_oak_fence"
	}
	min, max := p.box.Min, p.box.Max
	corridorLength := int32(p.sections*5 - 1)
	random := env.Random
	if p.kind == "corridor" {
		for y := int32(0); y <= 1; y++ {
			for x := int32(0); x <= 2; x++ {
				for z := int32(0); z <= corridorLength; z++ {
					wx, wy, wz := mineLocal(p, x, y, z)
					put(wx, wy, wz, "cave_air", nil)
				}
			}
		}
		for y := int32(2); y <= 2; y++ {
			for x := int32(0); x <= 2; x++ {
				for z := int32(0); z <= corridorLength; z++ {
					// generateMaybeBox places unless the draw exceeds the
					// probability.
					if !(random.NextFloat() > 0.8) {
						wx, wy, wz := mineLocal(p, x, y, z)
						put(wx, wy, wz, "cave_air", nil)
					}
				}
			}
		}
		if p.spider {
			for y := int32(0); y <= 1; y++ {
				for x := int32(0); x <= 2; x++ {
					for z := int32(0); z <= corridorLength; z++ {
						// The cobwebs of spider corridors have to be inside:
						// generateMaybeBox with hasToBeInside set.
						if !(random.NextFloat() > 0.6) && mineInterior(p, clip, env, journal, x, y, z) {
							wx, wy, wz := mineLocal(p, x, y, z)
							put(wx, wy, wz, "cobweb", nil)
						}
					}
				}
			}
		}
	} else if p.kind == "room" {
		generateBox := func(x0, y0, z0, x1, y1, z1 int32) {
			for y := y0; y <= y1; y++ {
				for x := x0; x <= x1; x++ {
					for z := z0; z <= z1; z++ {
						put(x, y, z, "cave_air", nil)
					}
				}
			}
		}
		generateBox(min[0], min[1]+1, min[2], max[0], min32(min[1]+3, max[1]), max[2])
		for _, entrance := range p.entrances {
			generateBox(entrance.Min[0], entrance.Max[1]-2, entrance.Min[2], entrance.Max[0], entrance.Max[1], entrance.Max[2])
		}
		dx := float32(max[0] - min[0] + 1)
		dy := float32(max[1] - (min[1] + 4) + 1)
		dz := float32(max[2] - min[2] + 1)
		cx := float32(min[0]) + dx/2
		cz := float32(min[2]) + dz/2
		for y := min[1] + 4; y <= max[1]; y++ {
			ny := float32(y-(min[1]+4)) / dy
			for x := min[0]; x <= max[0]; x++ {
				nx := (float32(x) - cx) / (dx * 0.5)
				for z := min[2]; z <= max[2]; z++ {
					nz := (float32(z) - cz) / (dz * 0.5)
					if nx*nx+ny*ny+nz*nz <= 1.05 {
						put(x, y, z, "cave_air", nil)
					}
				}
			}
		}
	}
	if p.kind == "corridor" {

		spiderPlaced := false
		for section := range p.sections {
			z := int32(2 + section*5)
			supported := true
			for x := int32(0); x <= 2; x++ {
				wx, wy, wz := mineLocal(p, x, 3, z)
				if !journal.inside(wx, wy, wz) || mineJournalAir(journal, wx, wy, wz) {
					supported = false
				}
			}
			if supported {
				for y := int32(0); y < 2; y++ {
					wx, wy, wz := mineLocal(p, 0, y, z)
					put(wx, wy, wz, fence, map[string]any{"west": true, "waterlogged": false})
				}
				for y := int32(0); y < 2; y++ {
					wx, wy, wz := mineLocal(p, 2, y, z)
					put(wx, wy, wz, fence, map[string]any{"east": true, "waterlogged": false})
				}
				if random.NextInt(4) == 0 {
					for _, x := range []int32{0, 2} {
						wx, wy, wz := mineLocal(p, x, 2, z)
						put(wx, wy, wz, plank, nil)
					}
				} else {
					for x := int32(0); x <= 2; x++ {
						wx, wy, wz := mineLocal(p, x, 2, z)
						put(wx, wy, wz, plank, nil)
					}
					for _, torchZ := range []int32{z - 1, z + 1} {
						if random.NextFloat() < 0.05 {
							wx, wy, wz := mineLocal(p, 1, 2, torchZ)
							facing := "north"
							if torchZ < z {
								facing = "south"
							}
							put(wx, wy, wz, "wall_torch", map[string]any{"facing": facing})
						}
					}
				}
			}
			for _, candidate := range [][3]int32{{0, 2, z - 1}, {2, 2, z - 1}, {0, 2, z + 1}, {2, 2, z + 1}} {
				mineMaybeCobweb(p, clip, env, journal, random, 0.1, candidate[0], candidate[1], candidate[2])
			}
			for _, candidate := range [][3]int32{{0, 2, z - 2}, {2, 2, z - 2}, {0, 2, z + 2}, {2, 2, z + 2}} {
				mineMaybeCobweb(p, clip, env, journal, random, 0.05, candidate[0], candidate[1], candidate[2])
			}
			for _, spot := range [][3]int32{{2, 0, z - 1}, {0, 0, z + 1}} {
				if random.NextInt(100) == 0 {
					mineLootChest(p, &out, journal, random, spot[0], spot[1], spot[2], "minecraft:chests/abandoned_mineshaft")
				}
			}
			if p.spider && !spiderPlaced && (env.PieceState == nil || !env.PieceState.SpawnerPlaced) {
				sz := z - 1 + random.NextInt(3)
				wx, wy, wz := mineLocal(p, 1, 0, sz)
				if journal.inside(wx, wy, wz) && mineInterior(p, clip, env, journal, 1, 0, sz) {
					spiderPlaced = true
					if env.PieceState != nil {
						env.PieceState.SpawnerPlaced = true
					}
					writeIndex := len(out.Blocks)
					if journal.set(wx, wy, wz, world.BlockState{Name: "minecraft:spawner"}) && writeIndex < len(out.Blocks) {
						out.Blocks[writeIndex].NBT = map[string]any{"id": "minecraft:mob_spawner", "SpawnData": map[string]any{"entity": map[string]any{"id": "minecraft:cave_spider"}}}
					}
				}
			}
		}
		for x := int32(0); x <= 2; x++ {
			for z := int32(0); z <= corridorLength; z++ {
				if !mineInterior(p, clip, env, journal, x, -1, z) {
					continue
				}
				wx, wy, wz := mineLocal(p, x, -1, z)
				if !mineSturdy(journal, wx, wy, wz, 1) {
					journal.set(wx, wy, wz, world.BlockState{Name: "minecraft:" + plank})
				}
			}
		}
		if p.sections > 0 {
			last := int32(2)
			if p.sections > 1 {
				last = corridorLength - 2
			}
			plankName := "minecraft:oak_planks"
			if p.wood == "mesa" {
				plankName = "minecraft:dark_oak_planks"
			}
			for _, z := range []int32{2, last} {
				for _, x := range []int32{0, 2} {
					if !mineInterior(p, clip, env, journal, x, -1, z) {
						continue
					}
					wx, wy, wz := mineLocal(p, x, -1, z)
					if mineJournalName(journal, wx, wy, wz) == plankName {
						mineSupportColumn(p, env, journal, x, -1, z, log, fence)
					}
				}
			}
		}
		if p.rails {
			for z := int32(0); z <= corridorLength; z++ {
				wx, wy, wz := mineLocal(p, 1, 0, z)
				if !journal.inside(wx, wy, wz) {
					continue
				}
				fx, fy, fz := mineLocal(p, 1, -1, z)
				shape, err := gamedata.BlockGenerationShapeID(journal.getBlockID(fx, fy, fz))
				if err != nil {
					panic(err)
				}
				if !shape.SolidRender {
					continue
				}
				chance := float32(0.9)
				if mineInterior(p, clip, env, journal, 1, 0, z) {
					chance = 0.7
				}
				if random.NextFloat() < chance {
					put(wx, wy, wz, "rail", map[string]any{"shape": "north_south", "waterlogged": false})
				}
			}
		}
	}
	if p.kind == "crossing" {
		two := max[1]-min[1]+1 > 3
		lo, hi := min[1], max[1]
		generateBox := func(x0, y0, z0, x1, y1, z1 int32) {
			for y := y0; y <= y1; y++ {
				for x := x0; x <= x1; x++ {
					for z := z0; z <= z1; z++ {
						put(x, y, z, "cave_air", nil)
					}
				}
			}
		}
		if two {
			generateBox(min[0]+1, lo, min[2], max[0]-1, lo+2, max[2])
			generateBox(min[0], lo, min[2]+1, max[0], lo+2, max[2]-1)
			generateBox(min[0]+1, hi-2, min[2], max[0]-1, hi, max[2])
			generateBox(min[0], hi-2, min[2]+1, max[0], hi, max[2]-1)
			generateBox(min[0]+1, lo+3, min[2]+1, max[0]-1, lo+3, max[2]-1)
		} else {
			generateBox(min[0]+1, lo, min[2], max[0]-1, hi, max[2])
			generateBox(min[0], lo, min[2]+1, max[0], hi, max[2]-1)
		}
		for _, corner := range [][2]int32{{min[0] + 1, min[2] + 1}, {min[0] + 1, max[2] - 1}, {max[0] - 1, min[2] + 1}, {max[0] - 1, max[2] - 1}} {
			if !mineJournalAir(journal, corner[0], hi+1, corner[1]) {
				for y := lo; y <= hi; y++ {
					put(corner[0], y, corner[1], plank, nil)
				}
			}
		}
		for x := min[0]; x <= max[0]; x++ {
			for z := min[2]; z <= max[2]; z++ {
				y := lo - 1
				if !journal.inside(x, y+1, z) || y+1 >= mineOceanFloorHeight(env, journal, x, z) || mineSturdy(journal, x, y, z, 1) {
					continue
				}
				journal.set(x, y, z, world.BlockState{Name: "minecraft:" + plank})
			}
		}
	}
	if p.kind == "stairs" {
		generateBox := func(x0, y0, z0, x1, y1, z1 int32) {
			for y := y0; y <= y1; y++ {
				for x := x0; x <= x1; x++ {
					for z := z0; z <= z1; z++ {
						wx, wy, wz := mineLocal(p, x, y, z)
						put(wx, wy, wz, "cave_air", nil)
					}
				}
			}
		}
		generateBox(0, 5, 0, 2, 7, 1)
		generateBox(0, 0, 7, 2, 2, 8)
		for i := int32(0); i < 5; i++ {
			y0 := int32(5) - i
			if i < 4 {
				y0--
			}
			generateBox(0, y0, 2+i, 2, 7-i, 2+i)
		}
	}
	return out, nil
}

type mineGraph struct {
	pieces []minePiece
	boxes  []structure.Box
	r      *vanilla.Random
	wood   string
	origin [3]int32
}

func (g *mineGraph) branch(p minePiece, depth int) {
	b := p.box
	if p.kind == "room" {
		heightSpace := b.Max[1] - b.Min[1] - 3
		if heightSpace <= 0 {
			heightSpace = 1
		}
		for side := range 4 {
			span := b.Max[0] - b.Min[0] + 1
			if side >= 2 {
				span = b.Max[2] - b.Min[2] + 1
			}
			pos := int32(0)
			for pos < span {
				pos += g.r.NextInt(span)
				if pos+3 > span {
					break
				}
				y := b.Min[1] + g.r.NextInt(heightSpace) + 1
				x, z := b.Min[0]+pos, b.Min[2]+pos
				dir := "north"
				switch side {
				case 0:
					z = b.Min[2] - 1
				case 1:
					z = b.Max[2] + 1
					dir = "south"
				case 2:
					x, z = b.Min[0]-1, b.Min[2]+pos
					dir = "west"
				case 3:
					x, z = b.Max[0]+1, b.Min[2]+pos
					dir = "east"
				}
				childIndex := len(g.pieces)
				g.child(x, y, z, dir, depth+1)
				if childIndex < len(g.pieces) {
					cb := g.pieces[childIndex].box
					entrance := cb
					switch side {
					case 0:
						entrance.Min[2] = b.Min[2]
						entrance.Max[2] = b.Min[2] + 1
					case 1:
						entrance.Min[2] = b.Max[2] - 1
						entrance.Max[2] = b.Max[2]
					case 2:
						entrance.Min[0] = b.Min[0]
						entrance.Max[0] = b.Min[0] + 1
					case 3:
						entrance.Min[0] = b.Max[0] - 1
						entrance.Max[0] = b.Max[0]
					}
					for i := range g.pieces {
						if g.pieces[i].kind == "room" && g.pieces[i].box == b {
							g.pieces[i].entrances = append(g.pieces[i].entrances, entrance)
							break
						}
					}
				}
				pos += 4
			}
		}
		return
	}
	if p.kind == "corridor" {
		end := g.r.NextInt(4)
		y := func() int32 { return b.Min[1] - 1 + g.r.NextInt(3) }
		switch p.facing {
		case "north":
			if end <= 1 {
				g.child(b.Min[0], y(), b.Min[2]-1, "north", depth+1)
			} else if end == 2 {
				g.child(b.Min[0]-1, y(), b.Min[2], "west", depth+1)
			} else {
				g.child(b.Max[0]+1, y(), b.Min[2], "east", depth+1)
			}
		case "south":
			if end <= 1 {
				g.child(b.Min[0], y(), b.Max[2]+1, "south", depth+1)
			} else if end == 2 {
				g.child(b.Min[0]-1, y(), b.Max[2]-3, "west", depth+1)
			} else {
				g.child(b.Max[0]+1, y(), b.Max[2]-3, "east", depth+1)
			}
		case "west":
			if end <= 1 {
				g.child(b.Min[0]-1, y(), b.Min[2], "west", depth+1)
			} else if end == 2 {
				g.child(b.Min[0], y(), b.Min[2]-1, "north", depth+1)
			} else {
				g.child(b.Min[0], y(), b.Max[2]+1, "south", depth+1)
			}
		case "east":
			if end <= 1 {
				g.child(b.Max[0]+1, y(), b.Min[2], "east", depth+1)
			} else if end == 2 {
				g.child(b.Max[0]-3, y(), b.Min[2]-1, "north", depth+1)
			} else {
				g.child(b.Max[0]-3, y(), b.Max[2]+1, "south", depth+1)
			}
		}
		if depth < 8 {
			if p.facing != "north" && p.facing != "south" {
				for x := b.Min[0] + 3; x+3 <= b.Max[0]; x += 5 {
					switch g.r.NextInt(5) {
					case 0:
						g.child(x, b.Min[1], b.Min[2]-1, "north", depth+2)
					case 1:
						g.child(x, b.Min[1], b.Max[2]+1, "south", depth+2)
					}
				}
			} else {
				for z := b.Min[2] + 3; z+3 <= b.Max[2]; z += 5 {
					switch g.r.NextInt(5) {
					case 0:
						g.child(b.Min[0]-1, b.Min[1], z, "west", depth+2)
					case 1:
						g.child(b.Max[0]+1, b.Min[1], z, "east", depth+2)
					}
				}
			}
		}
		return
	}
	if p.kind == "crossing" {
		switch p.facing {
		case "north":
			g.child(b.Min[0]+1, b.Min[1], b.Min[2]-1, "north", depth+1)
			g.child(b.Min[0]-1, b.Min[1], b.Min[2]+1, "west", depth+1)
			g.child(b.Max[0]+1, b.Min[1], b.Min[2]+1, "east", depth+1)
		case "south":
			g.child(b.Min[0]+1, b.Min[1], b.Max[2]+1, "south", depth+1)
			g.child(b.Min[0]-1, b.Min[1], b.Min[2]+1, "west", depth+1)
			g.child(b.Max[0]+1, b.Min[1], b.Min[2]+1, "east", depth+1)
		case "west":
			g.child(b.Min[0]+1, b.Min[1], b.Min[2]-1, "north", depth+1)
			g.child(b.Min[0]+1, b.Min[1], b.Max[2]+1, "south", depth+1)
			g.child(b.Min[0]-1, b.Min[1], b.Min[2]+1, "west", depth+1)
		case "east":
			g.child(b.Min[0]+1, b.Min[1], b.Min[2]-1, "north", depth+1)
			g.child(b.Min[0]+1, b.Min[1], b.Max[2]+1, "south", depth+1)
			g.child(b.Max[0]+1, b.Min[1], b.Min[2]+1, "east", depth+1)
		}
		if b.Max[1]-b.Min[1] > 3 {
			if g.r.NextBoolean() {
				g.child(b.Min[0]+1, b.Min[1]+4, b.Min[2]-1, "north", depth+1)
			}
			if g.r.NextBoolean() {
				g.child(b.Min[0]-1, b.Min[1]+4, b.Min[2]+1, "west", depth+1)
			}
			if g.r.NextBoolean() {
				g.child(b.Max[0]+1, b.Min[1]+4, b.Min[2]+1, "east", depth+1)
			}
			if g.r.NextBoolean() {
				g.child(b.Min[0]+1, b.Min[1]+4, b.Max[2]+1, "south", depth+1)
			}
		}
		return
	}
	if p.kind == "stairs" {
		x, y, z := b.Min[0], b.Min[1], b.Min[2]
		switch p.facing {
		case "north":
			z--
		case "south":
			z = b.Max[2] + 1
		case "west":
			x--
		case "east":
			x = b.Max[0] + 1
		}
		g.child(x, y, z, p.facing, depth+1)
	}
}
