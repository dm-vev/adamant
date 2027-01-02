package overworld

import (
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world/generator/advanced/internal/structure"
)

// modernMonumentChild describes a Java child piece before its bounding box is
// moved by the MonumentBuilding's getWorldPos(9, 0, 22) offset.
type modernMonumentChild struct {
	kind   modernMonumentChildKind
	room   int
	design int
}

type modernMonumentChildKind uint8

const (
	monumentChildCore modernMonumentChildKind = iota
	monumentChildDoubleX
	monumentChildDoubleXY
	monumentChildDoubleY
	monumentChildDoubleYZ
	monumentChildDoubleZ
	monumentChildEntry
	monumentChildSimple
	monumentChildSimpleTop
	monumentChildWing
	monumentChildPenthouse
)

// fitModernMonumentRooms reproduces the Java fitter ordering and claim
// transitions. The graph builder already claims the source room and core's
// eight-room volume. Room children are returned in room-definition order,
// followed by the left wing, right wing, and penthouse.
func fitModernMonumentRooms(piece *modernOceanMonumentPiece, random *vanilla.Random) []modernMonumentChild {
	children := make([]modernMonumentChild, 0, 49)
	children = append(children,
		modernMonumentChild{kind: monumentChildEntry, room: 2},
		modernMonumentChild{kind: monumentChildCore, room: piece.core},
	)
	for _, index := range piece.roomOrder {
		room := &piece.rooms[index]
		if room.index < 0 || room.claimed || room.index >= 1000 {
			continue
		}
		east := room.connections[monumentEast]
		up := room.connections[monumentUp]
		north := room.connections[monumentNorth]
		var kind modernMonumentChildKind
		switch {
		case room.hasOpening[monumentEast] && east >= 0 && !piece.rooms[east].claimed && room.hasOpening[monumentUp] && up >= 0 && !piece.rooms[up].claimed && piece.rooms[east].hasOpening[monumentUp] && piece.rooms[east].connections[monumentUp] >= 0 && !piece.rooms[piece.rooms[east].connections[monumentUp]].claimed:
			kind = monumentChildDoubleXY
			room.claimed = true
			piece.rooms[east].claimed = true
			piece.rooms[up].claimed = true
			piece.rooms[piece.rooms[east].connections[monumentUp]].claimed = true
		case room.hasOpening[monumentNorth] && north >= 0 && !piece.rooms[north].claimed && room.hasOpening[monumentUp] && up >= 0 && !piece.rooms[up].claimed && piece.rooms[north].hasOpening[monumentUp] && piece.rooms[north].connections[monumentUp] >= 0 && !piece.rooms[piece.rooms[north].connections[monumentUp]].claimed:
			kind = monumentChildDoubleYZ
			room.claimed = true
			piece.rooms[north].claimed = true
			piece.rooms[up].claimed = true
			piece.rooms[piece.rooms[north].connections[monumentUp]].claimed = true
		case room.hasOpening[monumentNorth] && north >= 0 && !piece.rooms[north].claimed:
			kind = monumentChildDoubleZ
			room.claimed = true
			piece.rooms[north].claimed = true
		case room.hasOpening[monumentEast] && east >= 0 && !piece.rooms[east].claimed:
			kind = monumentChildDoubleX
			room.claimed = true
			piece.rooms[east].claimed = true
		case room.hasOpening[monumentUp] && up >= 0 && !piece.rooms[up].claimed:
			kind = monumentChildDoubleY
			room.claimed = true
			piece.rooms[up].claimed = true
		case !room.hasOpening[monumentWest] && !room.hasOpening[monumentEast] && !room.hasOpening[monumentNorth] && !room.hasOpening[monumentSouth] && !room.hasOpening[monumentUp]:
			kind = monumentChildSimpleTop
			room.claimed = true
		default:
			kind = monumentChildSimple
			room.claimed = true
		}
		child := modernMonumentChild{kind: kind, room: index}
		if kind == monumentChildSimple {
			child.design = int(random.NextInt(3))
		}
		children = append(children, child)
	}
	// Java draws one signed int, then increments it for the second wing; the
	// wing constructor masks each value to one bit.
	wingRandom := random.NextInt32()
	children = append(children,
		modernMonumentChild{kind: monumentChildWing, room: 1001, design: int(wingRandom & 1)},
		modernMonumentChild{kind: monumentChildWing, room: 1002, design: int((wingRandom + 1) & 1)},
		modernMonumentChild{kind: monumentChildPenthouse, room: 1003},
	)
	return children
}

// modernMonumentChildRoomDimensions returns the room-grid dimensions used by
// Java's makeBoundingBox for each room child. Wings and penthouse instead use
// the shell's independently-created bounding boxes.
func modernMonumentChildRoomDimensions(kind modernMonumentChildKind) (width, height, depth int) {
	switch kind {
	case monumentChildCore:
		return 2, 2, 2
	case monumentChildDoubleX:
		return 2, 1, 1
	case monumentChildDoubleXY:
		return 2, 2, 1
	case monumentChildDoubleY:
		return 1, 2, 1
	case monumentChildDoubleYZ:
		return 1, 2, 2
	case monumentChildDoubleZ:
		return 1, 1, 2
	default:
		return 1, 1, 1
	}
}

// A child has the same orientation as the building. Translating within the
// building frame lets worldPos apply that orientation just once.
func modernMonumentChildToBuilding(piece *modernOceanMonumentPiece, child modernMonumentChild, x, y, z int32) [3]int32 {
	switch child.kind {
	case monumentChildWing:
		if child.room == 1002 {
			return [3]int32{34 + x, 1 + y, 1 + z}
		}
		return [3]int32{1 + x, 1 + y, 1 + z}
	case monumentChildPenthouse:
		return [3]int32{22 + x, 13 + y, 22 + z}
	default:
		index := piece.rooms[child.room].index
		rx, ry, rz := int32(index%5), int32(index/25), int32(index/5%5)
		return [3]int32{9 + 8*rx + x, 4*ry + y, 22 + 8*rz + z}
	}
}

func modernMonumentChildIntersects(piece *modernOceanMonumentPiece, child modernMonumentChild, clip structure.Bounds) bool {
	width, height, depth := modernMonumentChildRoomDimensions(child.kind)
	widthBlocks, heightBlocks, depthBlocks := width*8, height*4, depth*8
	switch child.kind {
	case monumentChildWing:
		widthBlocks, heightBlocks, depthBlocks = 23, 8, 21
	case monumentChildPenthouse:
		widthBlocks, heightBlocks, depthBlocks = 14, 5, 14
	}
	// Rotate the inclusive box in the building frame. Adding the world
	// origin in int64 keeps a far corner beyond MaxInt32 from wrapping.
	lo := modernMonumentChildToBuilding(piece, child, 0, 0, 0)
	x0, y0, z0 := int64(lo[0]), int64(lo[1])+39, int64(lo[2])
	x1, y1, z1 := x0+int64(widthBlocks)-1, y0+int64(heightBlocks)-1, z0+int64(depthBlocks)-1
	switch piece.orientation {
	case 0:
		z0, z1 = 57-z1, 57-z0
	case 1:
		x0, x1, z0, z1 = z0, z1, x0, x1
	case 2:
		// Already aligned with the world axes.
	default:
		x0, x1, z0, z1 = 57-z1, 57-z0, x0, x1
	}
	west, north := int64(piece.west), int64(piece.north)
	return west+x0 <= int64(clip.Max[0]) && west+x1 >= int64(clip.Min[0]) &&
		y0 <= int64(clip.Max[1]) && y1 >= int64(clip.Min[1]) &&
		north+z0 <= int64(clip.Max[2]) && north+z1 >= int64(clip.Min[2])
}
