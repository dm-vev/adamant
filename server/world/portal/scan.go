package portal

import (
	"container/list"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

// scanIteration contains data about a nether portal scan iteration.
type scanIteration struct {
	lastPos cube.Pos
	face    cube.Face
	first   bool
}

// multiAxisScan performs a scan on the Z and X axis, returning the result that had the most positions, although
// favouring the Z axis.
func multiAxisScan(framePos cube.Pos, tx *world.Tx, matchers []string) (cube.Axis, []cube.Pos, int, int, bool, bool) {
	positions, width, height, completed := scan(cube.Z, framePos, tx, matchers)
	positionsTwo, widthTwo, heightTwo, completedTwo := scan(cube.X, framePos, tx, matchers)
	if !completed && completedTwo {
		return cube.X, positionsTwo, widthTwo, heightTwo, completedTwo, len(positionsTwo) > 0
	}
	if !completed && len(positions) < minimumArea && len(positionsTwo) >= minimumArea {
		return cube.X, positionsTwo, widthTwo, heightTwo, completedTwo, len(positionsTwo) > 0
	}
	return cube.Z, positions, width, height, completed, len(positions) > 0
}

// scan performs a scan on the given axis for any of the provided matchers using a position and a world.
func scan(axis cube.Axis, framePos cube.Pos, tx *world.Tx, matchers []string) ([]cube.Pos, int, int, bool) {
	var minAxis, maxAxis, minY, maxY int
	positionsMap := make(map[cube.Pos]bool)
	bounds := tx.Range()
	axisCoord := func(pos cube.Pos) int {
		if axis == cube.Z {
			return pos.Z()
		}
		return pos.X()
	}

	completed := true
	queue := list.New()
	queue.PushBack(scanIteration{lastPos: framePos, first: true})
	for queue.Len() > 0 {
		e := queue.Front()
		queue.Remove(e)

		// Parse the latest iteration.
		iteration := e.Value.(scanIteration)
		pos := iteration.lastPos
		if !iteration.first {
			pos = pos.Side(iteration.face)
		}
		if pos.OutOfBounds(bounds) {
			completed = false
			continue
		}
		if positionsMap[pos] {
			continue
		}

		b := tx.Block(pos)
		if satisfiesMatchers(b, matchers) {
			// Add the position to the map.
			positionsMap[pos] = true

			ac, y := axisCoord(pos), pos.Y()
			if len(positionsMap) == 1 {
				minAxis, maxAxis = ac, ac
				minY, maxY = y, y
			} else {
				minAxis, maxAxis = min(minAxis, ac), max(maxAxis, ac)
				minY, maxY = min(minY, y), max(maxY, y)
			}

			// Make sure we don't exceed the maximum portal width or height.
			if maxAxis-minAxis+1 > maximumNetherPortalWidth || maxY-minY+1 > maximumNetherPortalHeight || len(positionsMap) > maximumNetherPortalWidth*maximumNetherPortalHeight {
				return []cube.Pos{}, 0, 0, false
			}

			// Plan new iterations.
			switch axis {
			case cube.Z:
				queue.PushBack(scanIteration{lastPos: pos, face: cube.FaceSouth})
				queue.PushBack(scanIteration{lastPos: pos, face: cube.FaceNorth})
			case cube.X:
				queue.PushBack(scanIteration{lastPos: pos, face: cube.FaceWest})
				queue.PushBack(scanIteration{lastPos: pos, face: cube.FaceEast})
			}
			queue.PushBack(scanIteration{lastPos: pos, face: cube.FaceUp})
			queue.PushBack(scanIteration{lastPos: pos, face: cube.FaceDown})
		} else if b != obsidian() {
			completed = false
		}
	}

	var width, height int
	if len(positionsMap) > 0 {
		width = maxAxis - minAxis + 1
		height = maxY - minY + 1
	}

	// Make sure we at least reach the minimum portal width and height.
	area, expectedArea := len(positionsMap), width*height
	completed = completed && width >= minimumNetherPortalWidth && height >= minimumNetherPortalHeight && area == expectedArea

	// Get the actual positions from the map.
	positions := make([]cube.Pos, 0, expectedArea)
	for pos := range positionsMap {
		positions = append(positions, pos)
	}
	return positions, width, height, completed
}

// satisfiesMatchers checks if the given block satisfies all matchers.
func satisfiesMatchers(b world.Block, matchers []string) bool {
	name, _ := b.EncodeBlock()
	for _, matcher := range matchers {
		if name == matcher {
			return true
		}
	}
	return false
}

// air returns an air block.
func air() world.Block {
	a, ok := world.BlockByName("minecraft:air", nil)
	if !ok {
		panic("could not find air block")
	}
	return a
}

// portal returns a portal block.
func portal(axis cube.Axis) world.Block {
	p, ok := world.BlockByName("minecraft:portal", map[string]interface{}{"portal_axis": axis.String()})
	if !ok {
		panic("could not find portal block")
	}
	return p
}

// obsidian returns an obsidian block.
func obsidian() world.Block {
	o, ok := world.BlockByName("minecraft:obsidian", nil)
	if !ok {
		panic("could not find obsidian block")
	}
	return o
}
