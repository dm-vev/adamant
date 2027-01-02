package end

import "github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"

type endCityRotation uint8

const (
	endCityRotNone endCityRotation = iota
	endCityRotClockwise90
	endCityRotClockwise180
	endCityRotCounterClockwise90
)

func (r endCityRotation) add(o endCityRotation) endCityRotation {
	return endCityRotation((uint8(r) + uint8(o)) & 3)
}

func (r endCityRotation) canonical() structure.Rotation {
	switch r {
	case endCityRotClockwise90:
		return structure.Clockwise90
	case endCityRotClockwise180:
		return structure.Clockwise180
	case endCityRotCounterClockwise90:
		return structure.CounterClockwise90
	default:
		return structure.None
	}
}

type endCityPos struct {
	x, y, z int
}

func (r endCityRotation) rotatePos(p endCityPos) endCityPos {
	switch r {
	case endCityRotCounterClockwise90:
		return endCityPos{x: p.z, y: p.y, z: -p.x}
	case endCityRotClockwise90:
		return endCityPos{x: -p.z, y: p.y, z: p.x}
	case endCityRotClockwise180:
		return endCityPos{x: -p.x, y: p.y, z: -p.z}
	default:
		return p
	}
}

type endCityBB struct {
	minX, minY, minZ int
	maxX, maxY, maxZ int
}

func (b endCityBB) intersects(o endCityBB) bool {
	return b.maxX >= o.minX && b.minX <= o.maxX && b.maxZ >= o.minZ && b.minZ <= o.maxZ && b.maxY >= o.minY && b.minY <= o.maxY
}

func (b endCityBB) intersectsXZ(minX, minZ, maxX, maxZ int) bool {
	return b.maxX >= minX && b.minX <= maxX && b.maxZ >= minZ && b.minZ <= maxZ
}

func (b *endCityBB) offset(x, y, z int) {
	b.minX += x
	b.minY += y
	b.minZ += z
	b.maxX += x
	b.maxY += y
	b.maxZ += z
}

func (b *endCityBB) expandTo(o endCityBB) {
	if o.minX < b.minX {
		b.minX = o.minX
	}
	if o.minY < b.minY {
		b.minY = o.minY
	}
	if o.minZ < b.minZ {
		b.minZ = o.minZ
	}
	if o.maxX > b.maxX {
		b.maxX = o.maxX
	}
	if o.maxY > b.maxY {
		b.maxY = o.maxY
	}
	if o.maxZ > b.maxZ {
		b.maxZ = o.maxZ
	}
}

type endCityPiece struct {
	pos       endCityPos
	rot       endCityRotation
	overwrite bool

	template      *endCityTemplate
	componentType int

	bb endCityBB
}

func endCityFindIntersecting(pieces []*endCityPiece, bb endCityBB) *endCityPiece {
	for _, p := range pieces {
		if p != nil && p.bb.intersects(bb) {
			return p
		}
	}
	return nil
}

func (g *End) newEndCityPiece(name string, pos endCityPos, rot endCityRotation, overwrite bool) (*endCityPiece, error) {
	t, err := getEndCityTemplate(name)
	if err != nil {
		return nil, err
	}
	p := &endCityPiece{
		pos:           pos,
		rot:           rot,
		overwrite:     overwrite,
		template:      t,
		componentType: 0,
	}
	p.bb = endCityPieceBoundingBox(p, t, rot)
	return p, nil
}

func (g *End) addEndCityPiece(parent *endCityPiece, offset endCityPos, name string, rot endCityRotation, overwrite bool) (*endCityPiece, error) {
	p, err := g.newEndCityPiece(name, parent.pos, rot, overwrite)
	if err != nil {
		return nil, err
	}
	delta := parent.rot.rotatePos(offset)
	p.pos.x += delta.x
	p.pos.y += delta.y
	p.pos.z += delta.z
	p.bb = endCityPieceBoundingBox(p, p.template, p.rot)
	return p, nil
}

func endCityPieceBoundingBox(piece *endCityPiece, t *endCityTemplate, rot endCityRotation) endCityBB {
	sizeX, sizeY, sizeZ := t.Size[0], t.Size[1], t.Size[2]
	if rot == endCityRotClockwise90 || rot == endCityRotCounterClockwise90 {
		sizeX, sizeZ = sizeZ, sizeX
	}

	bb := endCityBB{minX: 0, minY: 0, minZ: 0, maxX: sizeX - 1, maxY: sizeY - 1, maxZ: sizeZ - 1}
	switch rot {
	case endCityRotClockwise90:
		bb.offset(-(sizeX - 1), 0, 0)
	case endCityRotCounterClockwise90:
		bb.offset(0, 0, -(sizeZ - 1))
	case endCityRotClockwise180:
		bb.offset(-(sizeX - 1), 0, -(sizeZ - 1))
	}
	bb.offset(piece.pos.x, piece.pos.y, piece.pos.z)
	return bb
}
