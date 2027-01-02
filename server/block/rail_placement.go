package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

func railStraight(face cube.Face) RailDirection {
	if face == cube.FaceEast || face == cube.FaceWest {
		return RailEastWest
	}
	return RailNorthSouth
}

func railAscending(face cube.Face) RailDirection {
	switch face {
	case cube.FaceEast:
		return RailAscendingEast
	case cube.FaceWest:
		return RailAscendingWest
	case cube.FaceNorth:
		return RailAscendingNorth
	case cube.FaceSouth:
		return RailAscendingSouth
	default:
		return RailNorthSouth
	}
}

func railCurved(a, b cube.Face) RailDirection {
	switch {
	case (a == cube.FaceNorth && b == cube.FaceEast) || (a == cube.FaceEast && b == cube.FaceNorth):
		return RailNorthEast
	case (a == cube.FaceNorth && b == cube.FaceWest) || (a == cube.FaceWest && b == cube.FaceNorth):
		return RailNorthWest
	case (a == cube.FaceSouth && b == cube.FaceEast) || (a == cube.FaceEast && b == cube.FaceSouth):
		return RailSouthEast
	case (a == cube.FaceSouth && b == cube.FaceWest) || (a == cube.FaceWest && b == cube.FaceSouth):
		return RailSouthWest
	}
	return RailNorthSouth
}

func railStraightOrCurved(a, b cube.Face) RailDirection {
	if (a == cube.FaceNorth || a == cube.FaceSouth) && (b == cube.FaceNorth || b == cube.FaceSouth) {
		return RailNorthSouth
	}
	if (a == cube.FaceEast || a == cube.FaceWest) && (b == cube.FaceEast || b == cube.FaceWest) {
		return RailEastWest
	}
	return railCurved(a, b)
}

type railNeighbor struct {
	pos  cube.Pos
	face cube.Face
	rail railBlock
}

func railIsAbstract(r railBlock) bool {
	_, ok := r.(Rail)
	return ok
}

func railHasConnectingDirections(dir RailDirection, faces ...cube.Face) bool {
	connecting := dir.ConnectingFaces()
	for _, face := range faces {
		found := false
		for _, c := range connecting {
			if c == face {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func railNeighborForFace(neighbors []railNeighbor, face cube.Face) (railNeighbor, bool) {
	for _, n := range neighbors {
		if n.face == face {
			return n, true
		}
	}
	return railNeighbor{}, false
}

func railNeighborFaces(neighbors []railNeighbor) []cube.Face {
	faces := make([]cube.Face, 0, len(neighbors))
	for _, n := range neighbors {
		faces = append(faces, n.face)
	}
	return faces
}

func facesContainAll(faces []cube.Face, want []cube.Face) bool {
	for _, face := range want {
		found := false
		for _, f := range faces {
			if f == face {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func railCheckAround(pos cube.Pos, tx *world.Tx, faces []cube.Face) []railNeighbor {
	neighbors := make([]railNeighbor, 0, len(faces))
	for _, face := range faces {
		for _, target := range []cube.Pos{pos.Side(face), pos.Side(face).Side(cube.FaceUp), pos.Side(face).Side(cube.FaceDown)} {
			if r, ok := railAt(target, tx); ok {
				neighbors = append(neighbors, railNeighbor{pos: target, face: face, rail: r})
			}
		}
	}
	return neighbors
}

func railCheckConnected(pos cube.Pos, r railBlock, tx *world.Tx) []railNeighbor {
	neighbors := railCheckAround(pos, tx, r.RailDirection().ConnectingFaces())
	connected := make([]railNeighbor, 0, len(neighbors))
	for _, n := range neighbors {
		if railHasConnectingDirections(n.rail.RailDirection(), n.face.Opposite()) {
			connected = append(connected, n)
		}
	}
	return connected
}

func railCheckAroundAffected(pos cube.Pos, tx *world.Tx) []railNeighbor {
	neighbors := railCheckAround(pos, tx, []cube.Face{cube.FaceSouth, cube.FaceEast, cube.FaceWest, cube.FaceNorth})
	affected := make([]railNeighbor, 0, len(neighbors))
	for _, n := range neighbors {
		if len(railCheckConnected(n.pos, n.rail, tx)) != 2 {
			affected = append(affected, n)
		}
	}
	return affected
}

func railSetDirection(pos cube.Pos, tx *world.Tx, r railBlock, dir RailDirection) {
	if r.RailDirection() == dir {
		return
	}
	switch rail := r.(type) {
	case Rail:
		rail.Direction = dir
		tx.SetBlock(pos, rail, nil)
	case PoweredRail:
		rail.Direction = dir
		tx.SetBlock(pos, rail, nil)
	case DetectorRail:
		rail.Direction = dir
		tx.SetBlock(pos, rail, nil)
	case ActivatorRail:
		rail.Direction = dir
		tx.SetBlock(pos, rail, nil)
	}
}

func railConnectOne(pos cube.Pos, tx *world.Tx, other railNeighbor) RailDirection {
	delta := pos[1] - other.pos[1]
	connected := railCheckConnected(other.pos, other.rail, tx)
	if len(connected) == 0 {
		if delta == 1 {
			railSetDirection(other.pos, tx, other.rail, railAscending(other.face.Opposite()))
		} else {
			railSetDirection(other.pos, tx, other.rail, railStraight(other.face))
		}
		if delta == -1 {
			return railAscending(other.face)
		}
		return railStraight(other.face)
	}
	if len(connected) == 1 {
		faceConnected := connected[0].face
		if railIsAbstract(other.rail) && faceConnected != other.face {
			railSetDirection(other.pos, tx, other.rail, railCurved(other.face.Opposite(), faceConnected))
			if delta == -1 {
				return railAscending(other.face)
			}
			return railStraight(other.face)
		}
		if faceConnected == other.face {
			if !other.rail.RailDirection().Ascending() {
				if delta == 1 {
					railSetDirection(other.pos, tx, other.rail, railAscending(other.face.Opposite()))
				} else {
					railSetDirection(other.pos, tx, other.rail, railStraight(other.face))
				}
			}
			if delta == -1 {
				return railAscending(other.face)
			}
			return railStraight(other.face)
		}
		if railHasConnectingDirections(other.rail.RailDirection(), cube.FaceNorth, cube.FaceSouth) {
			if delta == 1 {
				railSetDirection(other.pos, tx, other.rail, railAscending(other.face.Opposite()))
			} else {
				railSetDirection(other.pos, tx, other.rail, railStraight(other.face))
			}
			if delta == -1 {
				return railAscending(other.face)
			}
			return railStraight(other.face)
		}
	}
	return RailNorthSouth
}

func railConnectTwo(pos cube.Pos, tx *world.Tx, rail1, rail2 railNeighbor) RailDirection {
	railConnectOne(pos, tx, rail1)
	railConnectOne(pos, tx, rail2)
	if rail1.face.Opposite() == rail2.face {
		delta1 := pos[1] - rail1.pos[1]
		delta2 := pos[1] - rail2.pos[1]
		if delta1 == -1 {
			return railAscending(rail1.face)
		} else if delta2 == -1 {
			return railAscending(rail2.face)
		}
	}
	return railStraightOrCurved(rail1.face, rail2.face)
}

func railPlaceDirection(pos cube.Pos, tx *world.Tx, rail railBlock, allowCurves bool) RailDirection {
	neighbors := railCheckAroundAffected(pos, tx)
	if len(neighbors) == 0 {
		return rail.RailDirection()
	}
	if len(neighbors) == 1 {
		return railConnectOne(pos, tx, neighbors[0])
	}
	if len(neighbors) == 4 {
		if allowCurves {
			south, okSouth := railNeighborForFace(neighbors, cube.FaceSouth)
			east, okEast := railNeighborForFace(neighbors, cube.FaceEast)
			if okSouth && okEast {
				return railConnectTwo(pos, tx, south, east)
			}
		} else {
			east, okEast := railNeighborForFace(neighbors, cube.FaceEast)
			west, okWest := railNeighborForFace(neighbors, cube.FaceWest)
			if okEast && okWest {
				return railConnectTwo(pos, tx, east, west)
			}
		}
	}
	if allowCurves {
		if len(neighbors) == 2 {
			return railConnectTwo(pos, tx, neighbors[0], neighbors[1])
		}
		faces := railNeighborFaces(neighbors)
		for _, dir := range []RailDirection{RailSouthEast, RailNorthEast, RailSouthWest} {
			connecting := dir.ConnectingFaces()
			if !facesContainAll(faces, connecting) {
				continue
			}
			first, okFirst := railNeighborForFace(neighbors, connecting[0])
			second, okSecond := railNeighborForFace(neighbors, connecting[1])
			if okFirst && okSecond {
				return railConnectTwo(pos, tx, first, second)
			}
		}
	} else {
		var face cube.Face
		var ok bool
		for _, n := range neighbors {
			if !ok || n.face > face {
				face = n.face
				ok = true
			}
		}
		if ok {
			if first, okFirst := railNeighborForFace(neighbors, face); okFirst {
				if second, okSecond := railNeighborForFace(neighbors, face.Opposite()); okSecond {
					return railConnectTwo(pos, tx, first, second)
				}
				return railConnectOne(pos, tx, first)
			}
		}
	}
	return RailNorthSouth
}

func railCanStay(pos cube.Pos, tx *world.Tx, dir RailDirection) bool {
	down := pos.Side(cube.FaceDown)
	if !tx.Block(down).Model().FaceSolid(down, cube.FaceUp, tx) {
		return false
	}
	if face, ok := dir.AscendingFace(); ok {
		side := pos.Side(face)
		if !tx.Block(side).Model().FaceSolid(side, cube.FaceUp, tx) {
			return false
		}
	}
	return true
}
