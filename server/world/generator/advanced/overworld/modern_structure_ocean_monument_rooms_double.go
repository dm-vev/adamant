package overworld

func (em monumentChildEmitter) emitDoubleX() {
	piece, child := em.piece, em.child
	box, water, fill, floor, put := em.box, em.water, em.fill, em.floor, em.put
	gray, light, lamp := monumentGray, monumentLight, monumentLamp
	r := piece.rooms[child.room]
	e := piece.rooms[r.connections[monumentEast]]
	if r.index/25 > 0 {
		floor(0, 0, r.hasOpening[monumentDown])
		floor(8, 0, e.hasOpening[monumentDown])
	}
	if r.connections[monumentUp] < 0 {
		fill(1, 4, 1, 7, 4, 6, gray)
	}
	if e.connections[monumentUp] < 0 {
		fill(8, 4, 1, 14, 4, 6, gray)
	}
	for _, v := range [][6]int32{{0, 3, 0, 0, 3, 7}, {15, 3, 0, 15, 3, 7}, {1, 3, 0, 15, 3, 0}, {1, 3, 7, 14, 3, 7}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
	for _, v := range [][6]int32{{0, 2, 0, 0, 2, 7}, {15, 2, 0, 15, 2, 7}, {1, 2, 0, 15, 2, 0}, {1, 2, 7, 14, 2, 7}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], gray)
	}
	for _, v := range [][6]int32{{0, 1, 0, 0, 1, 7}, {15, 1, 0, 15, 1, 7}, {1, 1, 0, 15, 1, 0}, {1, 1, 7, 14, 1, 7}, {5, 1, 0, 10, 1, 4}, {5, 3, 0, 10, 3, 4}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
	box(6, 2, 0, 9, 2, 3, gray)
	put(6, 2, 3, lamp)
	put(9, 2, 3, lamp)
	if r.hasOpening[monumentSouth] {
		water(3, 1, 0, 4, 2, 0)
	}
	if r.hasOpening[monumentNorth] {
		water(3, 1, 7, 4, 2, 7)
	}
	if r.hasOpening[monumentWest] {
		water(0, 1, 3, 0, 2, 4)
	}
	if e.hasOpening[monumentSouth] {
		water(11, 1, 0, 12, 2, 0)
	}
	if e.hasOpening[monumentNorth] {
		water(11, 1, 7, 12, 2, 7)
	}
	if e.hasOpening[monumentEast] {
		water(15, 1, 3, 15, 2, 4)
	}
}

func (e monumentChildEmitter) emitDoubleZ() {
	piece, child := e.piece, e.child
	box, water, fill, floor, put := e.box, e.water, e.fill, e.floor, e.put
	gray, light, lamp := monumentGray, monumentLight, monumentLamp
	r := piece.rooms[child.room]
	n := piece.rooms[r.connections[monumentNorth]]
	if r.index/25 > 0 {
		floor(0, 0, r.hasOpening[monumentDown])
		floor(0, 8, n.hasOpening[monumentDown])
	}
	if r.connections[monumentUp] < 0 {
		fill(1, 4, 1, 6, 4, 7, gray)
	}
	if n.connections[monumentUp] < 0 {
		fill(1, 4, 8, 6, 4, 14, gray)
	}
	for _, y := range []int32{1, 3} {
		s := light
		if y == 3 {
			s = light
		}
		box(0, y, 0, 0, y, 15, s)
		box(7, y, 0, 7, y, 15, s)
		box(1, y, 0, 7, y, 0, s)
		box(1, y, 15, 6, y, 15, s)
	}
	for _, v := range [][6]int32{{0, 2, 0, 0, 2, 15}, {7, 2, 0, 7, 2, 15}, {1, 2, 0, 7, 2, 0}, {1, 2, 15, 6, 2, 15}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], gray)
	}
	for _, v := range [][6]int32{{0, 3, 0, 0, 3, 15}, {7, 3, 0, 7, 3, 15}, {1, 3, 0, 7, 3, 0}, {1, 3, 15, 6, 3, 15}, {1, 1, 1, 1, 1, 2}, {6, 1, 1, 6, 1, 2}, {1, 3, 1, 1, 3, 2}, {6, 3, 1, 6, 3, 2}, {1, 1, 13, 1, 1, 14}, {6, 1, 13, 6, 1, 14}, {1, 3, 13, 1, 3, 14}, {6, 3, 13, 6, 3, 14}, {2, 1, 6, 2, 3, 6}, {5, 1, 6, 5, 3, 6}, {2, 1, 9, 2, 3, 9}, {5, 1, 9, 5, 3, 9}, {3, 2, 6, 4, 2, 6}, {3, 2, 9, 4, 2, 9}, {2, 2, 7, 2, 2, 8}, {5, 2, 7, 5, 2, 8}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
	for _, v := range [][3]int32{{2, 2, 5}, {5, 2, 5}, {2, 2, 10}, {5, 2, 10}} {
		put(v[0], v[1], v[2], lamp)
	}
	for _, v := range [][3]int32{{2, 3, 5}, {5, 3, 5}, {2, 3, 10}, {5, 3, 10}} {
		put(v[0], v[1], v[2], light)
	}
	if r.hasOpening[monumentSouth] {
		water(3, 1, 0, 4, 2, 0)
	}
	if r.hasOpening[monumentEast] {
		water(7, 1, 3, 7, 2, 4)
	}
	if r.hasOpening[monumentWest] {
		water(0, 1, 3, 0, 2, 4)
	}
	if n.hasOpening[monumentNorth] {
		water(3, 1, 15, 4, 2, 15)
	}
	if n.hasOpening[monumentWest] {
		water(0, 1, 11, 0, 2, 12)
	}
	if n.hasOpening[monumentEast] {
		water(7, 1, 11, 7, 2, 12)
	}
}

func (e monumentChildEmitter) emitDoubleY() {
	piece, child := e.piece, e.child
	box, fill, floor := e.box, e.fill, e.floor
	gray, light := monumentGray, monumentLight
	r := piece.rooms[child.room]
	a := piece.rooms[r.connections[monumentUp]]
	if r.index/25 > 0 {
		floor(0, 0, r.hasOpening[monumentDown])
	}
	if a.connections[monumentUp] < 0 {
		fill(1, 8, 1, 6, 8, 6, gray)
	}
	for _, y := range []int32{4} {
		box(0, y, 0, 0, y, 7, light)
		box(7, y, 0, 7, y, 7, light)
		box(1, y, 0, 6, y, 0, light)
		box(1, y, 7, 6, y, 7, light)
	}
	for _, v := range [][6]int32{{2, 4, 1, 2, 4, 2}, {1, 4, 2, 1, 4, 2}, {5, 4, 1, 5, 4, 2}, {6, 4, 2, 6, 4, 2}, {2, 4, 5, 2, 4, 6}, {1, 4, 5, 1, 4, 5}, {5, 4, 5, 5, 4, 6}, {6, 4, 5, 6, 4, 5}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
	rIndex := child.room
	for _, y := range []int32{1, 5} {
		dd := &piece.rooms[rIndex]
		if dd.hasOpening[monumentSouth] {
			box(2, y, 0, 2, y+2, 0, light)
			box(5, y, 0, 5, y+2, 0, light)
			box(3, y+2, 0, 4, y+2, 0, light)
		} else {
			box(0, y, 0, 7, y+2, 0, light)
			box(0, y+1, 0, 7, y+1, 0, gray)
		}
		if dd.hasOpening[monumentNorth] {
			box(2, y, 7, 2, y+2, 7, light)
			box(5, y, 7, 5, y+2, 7, light)
			box(3, y+2, 7, 4, y+2, 7, light)
		} else {
			box(0, y, 7, 7, y+2, 7, light)
			box(0, y+1, 7, 7, y+1, 7, gray)
		}
		if dd.hasOpening[monumentWest] {
			box(0, y, 2, 0, y+2, 2, light)
			box(0, y, 5, 0, y+2, 5, light)
			box(0, y+2, 3, 0, y+2, 4, light)
		} else {
			box(0, y, 0, 0, y+2, 7, light)
			box(0, y+1, 0, 0, y+1, 7, gray)
		}
		if dd.hasOpening[monumentEast] {
			box(7, y, 2, 7, y+2, 2, light)
			box(7, y, 5, 7, y+2, 5, light)
			box(7, y+2, 3, 7, y+2, 4, light)
		} else {
			box(7, y, 0, 7, y+2, 7, light)
			box(7, y+1, 0, 7, y+1, 7, gray)
		}
		rIndex = piece.rooms[rIndex].connections[monumentUp]
	}
}

func (em monumentChildEmitter) emitDoubleXY() {
	piece, child := em.piece, em.child
	box, water, fill, floor, put := em.box, em.water, em.fill, em.floor, em.put
	gray, light, lamp := monumentGray, monumentLight, monumentLamp
	r := piece.rooms[child.room]
	e := piece.rooms[r.connections[monumentEast]]
	u := piece.rooms[r.connections[monumentUp]]
	eu := piece.rooms[e.connections[monumentUp]]
	if r.index/25 > 0 {
		floor(0, 0, r.hasOpening[monumentDown])
		floor(8, 0, e.hasOpening[monumentDown])
	}
	if u.connections[monumentUp] < 0 {
		fill(1, 8, 1, 7, 8, 6, gray)
	}
	if eu.connections[monumentUp] < 0 {
		fill(8, 8, 1, 14, 8, 6, gray)
	}
	for y := int32(1); y <= 7; y++ {
		s := light
		if y == 2 || y == 6 {
			s = gray
		}
		box(0, y, 0, 0, y, 7, s)
		box(15, y, 0, 15, y, 7, s)
		box(1, y, 0, 15, y, 0, s)
		box(1, y, 7, 14, y, 7, s)
	}
	for _, v := range [][6]int32{{2, 1, 3, 2, 7, 4}, {3, 1, 2, 4, 7, 2}, {3, 1, 5, 4, 7, 5}, {13, 1, 3, 13, 7, 4}, {11, 1, 2, 12, 7, 2}, {11, 1, 5, 12, 7, 5}, {5, 1, 3, 5, 3, 4}, {10, 1, 3, 10, 3, 4}, {5, 7, 2, 10, 7, 5}, {5, 5, 2, 5, 7, 2}, {10, 5, 2, 10, 7, 2}, {5, 5, 5, 5, 7, 5}, {10, 5, 5, 10, 7, 5}, {5, 4, 3, 6, 4, 4}, {9, 4, 3, 10, 4, 4}} {
		box(v[0], v[1], v[2], v[3], v[4], v[5], light)
	}
	for _, v := range [][3]int32{{6, 6, 2}, {9, 6, 2}, {6, 6, 5}, {9, 6, 5}} {
		put(v[0], v[1], v[2], light)
	}
	for _, v := range [][3]int32{{5, 4, 2}, {5, 4, 5}, {10, 4, 2}, {10, 4, 5}} {
		put(v[0], v[1], v[2], lamp)
	}
	for _, rr := range []struct {
		room       *modernMonumentRoom
		zoff, yoff int32
		east       bool
	}{{&r, 0, 0, false}, {&e, 0, 0, true}, {&u, 0, 4, false}, {&eu, 0, 4, true}} {
		rd := rr.room
		if rd.hasOpening[monumentSouth] {
			water(3, 1+rr.yoff, 0, 4, 2+rr.yoff, 0)
		}
		if rd.hasOpening[monumentNorth] {
			water(3, 1+rr.yoff, 7, 4, 2+rr.yoff, 7)
		}
		if rd.hasOpening[monumentWest] {
			water(0, 1+rr.yoff, 3, 0, 2+rr.yoff, 4)
		}
		if rr.east && rd.hasOpening[monumentEast] {
			water(15, 1+rr.yoff, 3, 15, 2+rr.yoff, 4)
		}
	}
}

func (e monumentChildEmitter) emitDoubleYZ() {
	piece, child := e.piece, e.child
	box, water, fill, floor := e.box, e.water, e.fill, e.floor
	gray, light, black, lamp := monumentGray, monumentLight, monumentBlack, monumentLamp
	r := piece.rooms[child.room]
	n := piece.rooms[r.connections[monumentNorth]]
	u := piece.rooms[r.connections[monumentUp]]
	nu := piece.rooms[n.connections[monumentUp]]
	if r.index/25 > 0 {
		floor(0, 0, r.hasOpening[monumentDown])
		floor(0, 8, n.hasOpening[monumentDown])
	}
	if u.connections[monumentUp] < 0 {
		fill(1, 8, 1, 6, 8, 7, gray)
	}
	if nu.connections[monumentUp] < 0 {
		fill(1, 8, 8, 6, 8, 14, gray)
	}
	for y := int32(1); y <= 7; y++ {
		s := light
		if y == 2 || y == 6 {
			s = gray
		}
		box(0, y, 0, 0, y, 15, s)
		box(7, y, 0, 7, y, 15, s)
		box(1, y, 0, 6, y, 0, s)
		box(1, y, 15, 6, y, 15, s)
	}
	for y := int32(1); y <= 7; y++ {
		s := black
		if y == 2 || y == 6 {
			s = lamp
		}
		box(3, y, 7, 4, y, 8, s)
	}
	if r.hasOpening[monumentSouth] {
		water(3, 1, 0, 4, 2, 0)
	}
	if r.hasOpening[monumentEast] {
		water(7, 1, 3, 7, 2, 4)
	}
	if r.hasOpening[monumentWest] {
		water(0, 1, 3, 0, 2, 4)
	}
	if n.hasOpening[monumentNorth] {
		water(3, 1, 15, 4, 2, 15)
	}
	if n.hasOpening[monumentWest] {
		water(0, 1, 11, 0, 2, 12)
	}
	if n.hasOpening[monumentEast] {
		water(7, 1, 11, 7, 2, 12)
	}
	if u.hasOpening[monumentEast] {
		water(7, 5, 3, 7, 6, 4)
		box(5, 4, 2, 6, 4, 5, light)
		box(6, 1, 2, 6, 3, 2, light)
		box(6, 1, 5, 6, 3, 5, light)
	}
	if u.hasOpening[monumentWest] {
		water(0, 5, 3, 0, 6, 4)
		box(1, 4, 2, 2, 4, 5, light)
		box(1, 1, 2, 1, 3, 2, light)
		box(1, 1, 5, 1, 3, 5, light)
	}
	if u.hasOpening[monumentSouth] {
		water(3, 5, 0, 4, 6, 0)
	}
	if nu.hasOpening[monumentNorth] {
		water(3, 5, 15, 4, 6, 15)
	}
	if nu.hasOpening[monumentWest] {
		water(0, 5, 11, 0, 6, 12)
		box(1, 4, 10, 2, 4, 13, light)
		box(1, 1, 10, 1, 3, 10, light)
		box(1, 1, 13, 1, 3, 13, light)
	}
	if nu.hasOpening[monumentEast] {
		water(7, 5, 11, 7, 6, 12)
		box(5, 4, 10, 6, 4, 13, light)
		box(6, 1, 10, 6, 3, 10, light)
		box(6, 1, 13, 6, 3, 13, light)
	}
}
