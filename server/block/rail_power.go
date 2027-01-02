package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

type railPowerMatcher func(world.Block) (RailDirection, bool)

func poweredRailMatch(b world.Block) (RailDirection, bool) {
	if r, ok := b.(PoweredRail); ok {
		return r.Direction, true
	}
	return RailNorthSouth, false
}

func activatorRailMatch(b world.Block) (RailDirection, bool) {
	if r, ok := b.(ActivatorRail); ok {
		return r.Direction, true
	}
	return RailNorthSouth, false
}

func railCheckSurrounding(pos cube.Pos, tx *world.Tx, relative bool, power int, match railPowerMatcher) int {
	if power >= 8 {
		return 0
	}
	rail, ok := railAt(pos, tx)
	if !ok {
		return 0
	}
	dx, dy, dz := pos[0], pos[1], pos[2]
	onStraight := true
	base := RailNorthSouth
	shape := rail.RailDirection()
	direction, configured := tx.Redstone().CircuitDirection(pos)
	if !configured {
		direction = railComponentDirection(shape)
	}
	if direction == cube.FaceWest {
		base = RailEastWest
	}
	if railComponentDirection(shape) != direction {
		shape = base
	}
	switch shape {
	case RailNorthSouth:
		if relative {
			dz++
		} else {
			dz--
		}
	case RailEastWest:
		if relative {
			dx--
		} else {
			dx++
		}
	case RailAscendingEast:
		if relative {
			dx--
		} else {
			dx++
			dy++
			onStraight = false
		}
	case RailAscendingWest:
		if relative {
			dx--
			dy++
			onStraight = false
		} else {
			dx++
		}
	case RailAscendingNorth:
		if relative {
			dz++
		} else {
			dz--
			dy++
			onStraight = false
		}
	case RailAscendingSouth:
		if relative {
			dz++
			dy++
			onStraight = false
		} else {
			dz--
		}
	default:
		return 0
	}
	strength := railCanPowered(cube.Pos{dx, dy, dz}, tx, direction, relative, power, match)
	if onStraight {
		strength = max(strength, railCanPowered(cube.Pos{dx, dy - 1, dz}, tx, direction, relative, power, match))
	}
	return strength
}

func railCanPowered(pos cube.Pos, tx *world.Tx, direction cube.Face, relative bool, power int, match railPowerMatcher) int {
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return 0
	}
	shape, ok := match(b)
	if !ok {
		return 0
	}
	configured, known := tx.Redstone().CircuitDirection(pos)
	if !known {
		configured = railComponentDirection(shape)
	}
	if configured != direction {
		return 0
	}
	if railDirectlyPowered(pos, tx, match) {
		return 8 - power
	}
	return railCheckSurrounding(pos, tx, relative, power+1, match)
}
