package overworld

func (e monumentChildEmitter) emitSimpleTop() {
	piece, child, random := e.piece, e.child, e.random
	box, water, fill, floor := e.box, e.water, e.fill, e.floor
	gray, light, black := monumentGray, monumentLight, monumentBlack
	r := piece.rooms[child.room]
	if r.index/25 > 0 {
		floor(0, 0, r.hasOpening[monumentDown])
	}
	if r.connections[monumentUp] < 0 {
		fill(1, 4, 1, 6, 4, 6, gray)
	}
	for x := int32(1); x <= 6; x++ {
		for z := int32(1); z <= 6; z++ {
			if random.NextInt(3) != 0 {
				y := int32(3)
				if random.NextInt(4) == 0 {
					y = 2
				}
				box(x, y, z, x, 3, z, "minecraft:wet_sponge")
			}
		}
	}
	box(0, 1, 0, 0, 1, 7, light)
	box(7, 1, 0, 7, 1, 7, light)
	box(1, 1, 0, 6, 1, 0, light)
	box(1, 1, 7, 6, 1, 7, light)
	box(0, 2, 0, 0, 2, 7, black)
	box(7, 2, 0, 7, 2, 7, black)
	box(1, 2, 0, 6, 2, 0, black)
	box(1, 2, 7, 6, 2, 7, black)
	box(0, 3, 0, 0, 3, 7, light)
	box(7, 3, 0, 7, 3, 7, light)
	box(1, 3, 0, 6, 3, 0, light)
	box(1, 3, 7, 6, 3, 7, light)
	box(0, 1, 3, 0, 2, 4, black)
	box(7, 1, 3, 7, 2, 4, black)
	box(3, 1, 0, 4, 2, 0, black)
	box(3, 1, 7, 4, 2, 7, black)
	if r.hasOpening[monumentSouth] {
		water(3, 1, 0, 4, 2, 0)
	}
}

func (e monumentChildEmitter) emitSimple() {
	r := e.piece.rooms[e.child.room]
	if r.index/25 > 0 {
		e.floor(0, 0, r.hasOpening[monumentDown])
	}
	if r.connections[monumentUp] < 0 {
		e.fill(1, 4, 1, 6, 4, 6, monumentGray)
	}
	count := 0
	for _, v := range r.hasOpening {
		if v {
			count++
		}
	}
	center := e.child.design != 0 && e.random.NextBoolean() && !r.hasOpening[monumentDown] && !r.hasOpening[monumentUp] && count > 1
	switch e.child.design {
	case 0:
		e.emitSimpleDesign0(r)
	case 1:
		e.emitSimpleDesign1(r)
	default:
		e.emitSimpleDesign2(r)
	}
	if center {
		e.box(3, 1, 3, 4, 1, 4, monumentLight)
		e.box(3, 2, 3, 4, 2, 4, monumentGray)
		e.box(3, 3, 3, 4, 3, 4, monumentLight)
	}
}

func (e monumentChildEmitter) emitSimpleDesign0(r modernMonumentRoom) {
	box, put := e.box, e.put
	gray, light, lamp := monumentGray, monumentLight, monumentLamp
	for _, v := range [][6]int32{{0, 1, 0, 2, 1, 2}, {0, 3, 0, 2, 3, 2}, {0, 2, 0, 0, 2, 2}, {1, 2, 0, 2, 2, 0}, {5, 1, 0, 7, 1, 2}, {5, 3, 0, 7, 3, 2}, {7, 2, 0, 7, 2, 2}, {5, 2, 0, 6, 2, 0}, {0, 1, 5, 2, 1, 7}, {0, 3, 5, 2, 3, 7}, {0, 2, 5, 0, 2, 7}, {1, 2, 7, 2, 2, 7}, {5, 1, 5, 7, 1, 7}, {5, 3, 5, 7, 3, 7}, {7, 2, 5, 7, 2, 7}, {5, 2, 7, 6, 2, 7}} {
		s := light
		if v[1] == 2 {
			s = gray
		}
		box(v[0], v[1], v[2], v[3], v[4], v[5], s)
	}
	for _, v := range [][3]int32{{1, 2, 1}, {6, 2, 1}, {1, 2, 6}, {6, 2, 6}} {
		put(v[0], v[1], v[2], lamp)
	}
	if r.hasOpening[monumentSouth] {
		box(3, 3, 0, 4, 3, 0, light)
	} else {
		box(3, 3, 0, 4, 3, 1, light)
		box(3, 2, 0, 4, 2, 0, gray)
		box(3, 1, 0, 4, 1, 1, light)
	}
	if r.hasOpening[monumentNorth] {
		box(3, 3, 7, 4, 3, 7, light)
	} else {
		box(3, 3, 6, 4, 3, 7, light)
		box(3, 2, 7, 4, 2, 7, gray)
		box(3, 1, 6, 4, 1, 7, light)
	}
	if r.hasOpening[monumentWest] {
		box(0, 3, 3, 0, 3, 4, light)
	} else {
		box(0, 3, 3, 1, 3, 4, light)
		box(0, 2, 3, 0, 2, 4, gray)
		box(0, 1, 3, 1, 1, 4, light)
	}
	if r.hasOpening[monumentEast] {
		box(7, 3, 3, 7, 3, 4, light)
	} else {
		box(6, 3, 3, 7, 3, 4, light)
		box(7, 2, 3, 7, 2, 4, gray)
		box(6, 1, 3, 7, 1, 4, light)
	}
}

func (e monumentChildEmitter) emitSimpleDesign1(r modernMonumentRoom) {
	box, put := e.box, e.put
	gray, light, lamp := monumentGray, monumentLight, monumentLamp
	for _, v := range [][6]int32{{2, 1, 2, 2, 3, 2}, {2, 1, 5, 2, 3, 5}, {5, 1, 5, 5, 3, 5}, {5, 1, 2, 5, 3, 2}, {0, 1, 0, 1, 3, 0}, {0, 1, 1, 0, 3, 1}, {0, 1, 7, 1, 3, 7}, {0, 1, 6, 0, 3, 6}, {6, 1, 7, 7, 3, 7}, {7, 1, 6, 7, 3, 6}, {6, 1, 0, 7, 3, 0}, {7, 1, 1, 7, 3, 1}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
	for _, v := range [][3]int32{{2, 2, 2}, {2, 2, 5}, {5, 2, 5}, {5, 2, 2}} {
		put(v[0], v[1], v[2], lamp)
	}
	for _, v := range [][3]int32{{1, 2, 0}, {0, 2, 1}, {1, 2, 7}, {0, 2, 6}, {6, 2, 7}, {7, 2, 6}, {6, 2, 0}, {7, 2, 1}} {
		put(v[0], v[1], v[2], gray)
	}
	if !r.hasOpening[monumentSouth] {
		box(1, 3, 0, 6, 3, 0, light)
		box(1, 2, 0, 6, 2, 0, gray)
		box(1, 1, 0, 6, 1, 0, light)
	}
	if !r.hasOpening[monumentNorth] {
		box(1, 3, 7, 6, 3, 7, light)
		box(1, 2, 7, 6, 2, 7, gray)
		box(1, 1, 7, 6, 1, 7, light)
	}
	if !r.hasOpening[monumentWest] {
		box(0, 3, 1, 0, 3, 6, light)
		box(0, 2, 1, 0, 2, 6, gray)
		box(0, 1, 1, 0, 1, 6, light)
	}
	if !r.hasOpening[monumentEast] {
		box(7, 3, 1, 7, 3, 6, light)
		box(7, 2, 1, 7, 2, 6, gray)
		box(7, 1, 1, 7, 1, 6, light)
	}
}

func (e monumentChildEmitter) emitSimpleDesign2(r modernMonumentRoom) {
	box, water := e.box, e.water
	light, black := monumentLight, monumentBlack
	for _, v := range [][6]int32{{0, 1, 0, 0, 1, 7}, {7, 1, 0, 7, 1, 7}, {1, 1, 0, 6, 1, 0}, {1, 1, 7, 6, 1, 7}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
	for _, v := range [][6]int32{{0, 2, 0, 0, 2, 7}, {7, 2, 0, 7, 2, 7}, {1, 2, 0, 6, 2, 0}, {1, 2, 7, 6, 2, 7}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], black)
	}
	for _, v := range [][6]int32{{0, 3, 0, 0, 3, 7}, {7, 3, 0, 7, 3, 7}, {1, 3, 0, 6, 3, 0}, {1, 3, 7, 6, 3, 7}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
	for _, v := range [][6]int32{{0, 1, 3, 0, 2, 4}, {7, 1, 3, 7, 2, 4}, {3, 1, 0, 4, 2, 0}, {3, 1, 7, 4, 2, 7}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], black)
	}
	for _, d := range []int{monumentSouth, monumentNorth, monumentWest, monumentEast} {
		if r.hasOpening[d] {
			switch d {
			case monumentSouth:
				water(3, 1, 0, 4, 2, 0)
			case monumentNorth:
				water(3, 1, 7, 4, 2, 7)
			case monumentWest:
				water(0, 1, 3, 0, 2, 4)
			case monumentEast:
				water(7, 1, 3, 7, 2, 4)
			}
		}
	}
}
