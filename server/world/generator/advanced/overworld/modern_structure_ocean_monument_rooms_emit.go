package overworld

import "github.com/dm-vev/adamant/server/internal/vanilla"

// modernMonumentRoomBlockSink receives child-piece local coordinates. The
// caller applies the child's Java bounding box/orientation transform and clip.
type modernMonumentRoomBlockSink func(x, y, z int32, state string)

func monumentIsWater(name string) bool {
	return name == "minecraft:water" || name == "minecraft:flowing_water"
}

const (
	monumentGray  = "minecraft:prismarine"
	monumentLight = "minecraft:prismarine_bricks"
	monumentBlack = "minecraft:dark_prismarine"
	monumentLamp  = "minecraft:sea_lantern"
)

type monumentChildEmitter struct {
	piece     *modernOceanMonumentPiece
	child     modernMonumentChild
	random    *vanilla.Random
	get       func(x, y, z int32) string
	fillWater func(x, y, z int32) bool
	put       modernMonumentRoomBlockSink
	spawn     func(x, y, z int32)
}

func (e monumentChildEmitter) box(x0, y0, z0, x1, y1, z1 int32, state string) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			for z := z0; z <= z1; z++ {
				e.put(x, y, z, state)
			}
		}
	}
}

func (e monumentChildEmitter) water(x0, y0, z0, x1, y1, z1 int32) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			for z := z0; z <= z1; z++ {
				old := e.get(x, y, z)
				if old == "minecraft:ice" || old == "minecraft:packed_ice" || old == "minecraft:blue_ice" || monumentIsWater(old) {
					continue
				}
				building := modernMonumentChildToBuilding(e.piece, e.child, x, y, z)
				state := "minecraft:water"
				if building[1]+39 >= 63 {
					state = "minecraft:air"
				}
				e.put(x, y, z, state)
			}
		}
	}
}

func (e monumentChildEmitter) fill(x0, y0, z0, x1, y1, z1 int32, state string) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			for z := z0; z <= z1; z++ {
				if e.fillWater(x, y, z) {
					e.put(x, y, z, state)
				}
			}
		}
	}
}

func (e monumentChildEmitter) floor(xoff, zoff int32, opening bool) {
	if !opening {
		e.box(xoff, 0, zoff, xoff+7, 0, zoff+7, monumentGray)
		return
	}
	e.box(xoff, 0, zoff, xoff+2, 0, zoff+7, monumentGray)
	e.box(xoff+5, 0, zoff, xoff+7, 0, zoff+7, monumentGray)
	e.box(xoff+3, 0, zoff, xoff+4, 0, zoff+2, monumentGray)
	e.box(xoff+3, 0, zoff+5, xoff+4, 0, zoff+7, monumentGray)
	e.box(xoff+3, 0, zoff+2, xoff+4, 0, zoff+2, monumentLight)
	e.box(xoff+3, 0, zoff+5, xoff+4, 0, zoff+5, monumentLight)
	e.box(xoff+2, 0, zoff+3, xoff+2, 0, zoff+4, monumentLight)
	e.box(xoff+5, 0, zoff+3, xoff+5, 0, zoff+4, monumentLight)
}

// emitModernMonumentChild emits exact child local geometry. get must observe
// prior shell/child writes; spawn receives child-local entity coordinates.
func emitModernMonumentChild(piece *modernOceanMonumentPiece, child modernMonumentChild, random *vanilla.Random, get func(x, y, z int32) string, fillWater func(x, y, z int32) bool, put modernMonumentRoomBlockSink, spawn func(x, y, z int32)) {
	e := monumentChildEmitter{piece: piece, child: child, random: random, get: get, fillWater: fillWater, put: put, spawn: spawn}
	switch child.kind {
	case monumentChildEntry:
		e.emitEntry()
	case monumentChildCore:
		e.emitCore()
	case monumentChildSimpleTop:
		e.emitSimpleTop()
	case monumentChildPenthouse:
		e.emitPenthouse()
	case monumentChildDoubleX:
		e.emitDoubleX()
	case monumentChildDoubleZ:
		e.emitDoubleZ()
	case monumentChildDoubleY:
		e.emitDoubleY()
	case monumentChildDoubleXY:
		e.emitDoubleXY()
	case monumentChildDoubleYZ:
		e.emitDoubleYZ()
	case monumentChildSimple:
		e.emitSimple()
	case monumentChildWing:
		e.emitWing()
	}
}

func (e monumentChildEmitter) emitEntry() {
	r := e.piece.rooms[e.child.room]
	box, water, light := e.box, e.water, monumentLight
	box(0, 3, 0, 2, 3, 7, light)
	box(5, 3, 0, 7, 3, 7, light)
	box(0, 2, 0, 1, 2, 7, light)
	box(6, 2, 0, 7, 2, 7, light)
	box(0, 1, 0, 0, 1, 7, light)
	box(7, 1, 0, 7, 1, 7, light)
	box(0, 1, 7, 7, 3, 7, light)
	box(1, 1, 0, 2, 3, 0, light)
	box(5, 1, 0, 6, 3, 0, light)
	if r.hasOpening[monumentNorth] {
		water(3, 1, 7, 4, 2, 7)
	}
	if r.hasOpening[monumentWest] {
		water(0, 1, 3, 1, 2, 4)
	}
	if r.hasOpening[monumentEast] {
		water(6, 1, 3, 7, 2, 4)
	}
}

func (e monumentChildEmitter) emitCore() {
	box, fill, put := e.box, e.fill, e.put
	gray, light, black, lamp := monumentGray, monumentLight, monumentBlack, monumentLamp
	fill(1, 8, 0, 14, 8, 14, gray)
	box(0, 7, 0, 0, 7, 15, light)
	box(15, 7, 0, 15, 7, 15, light)
	box(1, 7, 0, 15, 7, 0, light)
	box(1, 7, 15, 14, 7, 15, light)
	for y := int32(1); y <= 6; y++ {
		s := light
		if y == 2 || y == 6 {
			s = gray
		}
		for _, x := range []int32{0, 15} {
			box(x, y, 0, x, y, 1, s)
			box(x, y, 6, x, y, 9, s)
			box(x, y, 14, x, y, 15, s)
		}
		box(1, y, 0, 1, y, 0, s)
		box(6, y, 0, 9, y, 0, s)
		box(14, y, 0, 14, y, 0, s)
		box(1, y, 15, 14, y, 15, s)
	}
	box(6, 3, 6, 9, 6, 9, black)
	box(7, 4, 7, 8, 5, 8, "minecraft:gold_block")
	for _, y := range []int32{3, 6} {
		for _, x := range []int32{6, 9} {
			put(x, y, 6, lamp)
			put(x, y, 9, lamp)
		}
	}
	for _, v := range [][6]int32{{5, 1, 6, 5, 2, 6}, {5, 1, 9, 5, 2, 9}, {10, 1, 6, 10, 2, 6}, {10, 1, 9, 10, 2, 9}, {6, 1, 5, 6, 2, 5}, {9, 1, 5, 9, 2, 5}, {6, 1, 10, 6, 2, 10}, {9, 1, 10, 9, 2, 10}, {5, 2, 5, 5, 6, 5}, {5, 2, 10, 5, 6, 10}, {10, 2, 5, 10, 6, 5}, {10, 2, 10, 10, 6, 10}, {5, 7, 1, 5, 7, 6}, {10, 7, 1, 10, 7, 6}, {5, 7, 9, 5, 7, 14}, {10, 7, 9, 10, 7, 14}, {1, 7, 5, 6, 7, 5}, {1, 7, 10, 6, 7, 10}, {9, 7, 5, 14, 7, 5}, {9, 7, 10, 14, 7, 10}, {2, 1, 2, 2, 1, 3}, {3, 1, 2, 3, 1, 2}, {13, 1, 2, 13, 1, 3}, {12, 1, 2, 12, 1, 2}, {2, 1, 12, 2, 1, 13}, {3, 1, 13, 3, 1, 13}, {13, 1, 12, 13, 1, 13}, {12, 1, 13, 12, 1, 13}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
}

func (e monumentChildEmitter) emitPenthouse() {
	box, water, put, spawn := e.box, e.water, e.put, e.spawn
	gray, light, black, lamp := monumentGray, monumentLight, monumentBlack, monumentLamp
	box(2, -1, 2, 11, -1, 11, light)
	box(0, -1, 0, 1, -1, 11, gray)
	box(12, -1, 0, 13, -1, 11, gray)
	box(2, -1, 0, 11, -1, 1, gray)
	box(2, -1, 12, 11, -1, 13, gray)
	box(0, 0, 0, 0, 0, 13, light)
	box(13, 0, 0, 13, 0, 13, light)
	box(1, 0, 0, 12, 0, 0, light)
	box(1, 0, 13, 12, 0, 13, light)
	for _, i := range []int32{2, 5, 8, 11} {
		put(0, 0, i, lamp)
		put(13, 0, i, lamp)
		put(i, 0, 0, lamp)
	}
	box(2, 0, 3, 4, 0, 9, light)
	box(9, 0, 3, 11, 0, 9, light)
	box(4, 0, 9, 9, 0, 11, light)
	for _, v := range [][3]int32{{5, 0, 8}, {8, 0, 8}, {10, 0, 10}, {3, 0, 10}} {
		put(v[0], v[1], v[2], light)
	}
	box(3, 0, 3, 3, 0, 7, black)
	box(10, 0, 3, 10, 0, 7, black)
	box(6, 0, 10, 7, 0, 10, black)
	for _, x := range []int32{3, 10} {
		for _, z := range []int32{2, 5, 8} {
			box(x, 0, z, x, 2, z, light)
		}
	}
	box(5, 0, 10, 5, 2, 10, light)
	box(8, 0, 10, 8, 2, 10, light)
	box(6, -1, 7, 7, -1, 8, black)
	water(6, -1, 3, 7, -1, 4)
	spawn(6, 1, 6)
}

func (e monumentChildEmitter) emitWing() {
	child := e.child
	box, put, spawn := e.box, e.put, e.spawn
	light, black, lamp := monumentLight, monumentBlack, monumentLamp
	if child.design == 0 {
		for i := int32(0); i < 4; i++ {
			box(10-i, 3-i, 20-i, 12+i, 3-i, 20, light)
		}
		box(7, 0, 6, 15, 0, 16, light)
		box(6, 0, 6, 6, 3, 20, light)
		box(16, 0, 6, 16, 3, 20, light)
		box(7, 1, 7, 7, 1, 20, light)
		box(15, 1, 7, 15, 1, 20, light)
		box(7, 1, 6, 9, 3, 6, light)
		box(13, 1, 6, 15, 3, 6, light)
		box(8, 1, 7, 9, 1, 7, light)
		box(13, 1, 7, 14, 1, 7, light)
		box(9, 0, 5, 13, 0, 5, light)
		box(10, 0, 7, 12, 0, 7, black)
		box(8, 0, 10, 8, 0, 12, black)
		box(14, 0, 10, 14, 0, 12, black)
		for z := int32(18); z >= 7; z -= 3 {
			put(6, 3, z, lamp)
			put(16, 3, z, lamp)
		}
		for _, v := range [][3]int32{{10, 0, 10}, {12, 0, 10}, {10, 0, 12}, {12, 0, 12}, {8, 3, 6}, {14, 3, 6}} {
			put(v[0], v[1], v[2], lamp)
		}
		for _, x := range []int32{4, 18} {
			for _, z := range []int32{4, 18} {
				put(x, 2, z, light)
				put(x, 1, z, lamp)
				put(x, 0, z, light)
			}
		}
		put(9, 7, 20, light)
		put(13, 7, 20, light)
		box(6, 0, 21, 7, 4, 21, light)
		box(15, 0, 21, 16, 4, 21, light)
		spawn(11, 2, 16)
	} else {
		box(9, 3, 18, 13, 3, 20, light)
		box(9, 0, 18, 9, 2, 18, light)
		box(13, 0, 18, 13, 2, 18, light)
		for _, x := range []int32{9, 13} {
			put(x, 6, 20, light)
			put(x, 5, 20, lamp)
			put(x, 4, 20, light)
		}
		box(7, 3, 7, 15, 3, 14, light)
		for _, x := range []int32{10, 12} {
			for _, z := range []int32{10, 12} {
				box(x, 0, z, x, 6, z, light)
				put(x, 0, z, lamp)
				put(x, 4, z, lamp)
			}
		}
		for _, x := range []int32{8, 14} {
			for _, z := range []int32{7, 14} {
				box(x, 0, z, x, 2, z, light)
			}
		}
		box(8, 3, 8, 8, 3, 13, black)
		box(14, 3, 8, 14, 3, 13, black)
		spawn(11, 5, 13)
	}
}
