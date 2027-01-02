package overworld

import (
	"math"

	"github.com/dm-vev/adamant/server/internal/vanilla"
)

// placeModernSculkPatch ports SculkPatchFeature and the world-generation
// SculkSpreader. Cursor updates are deliberately sequential: each cursor sees
// block changes made by earlier cursors in the same attempt.
func placeModernSculkPatch(region *featureRegion, config map[string]any, origin featurePos, random *vanilla.Random) bool {
	chargeCount := featureNumber(config["charge_count"])
	amountPerCharge := featureNumber(config["amount_per_charge"])
	spreadAttempts := featureNumber(config["spread_attempts"])
	growthRounds := featureNumber(config["growth_rounds"])
	spreadRounds := featureNumber(config["spread_rounds"])
	if chargeCount < 1 || chargeCount > 32 || amountPerCharge < 1 || amountPerCharge > 500 || spreadAttempts < 1 || spreadAttempts > 64 || growthRounds < 0 || growthRounds > 8 || spreadRounds < 0 || spreadRounds > 8 {
		panic("overworld: invalid sculk patch configuration")
	}
	kind, _, _ := sculkNodeState(region, origin)
	if kind != sculkKindSculk && kind != sculkKindVein {
		if kind != sculkKindAir && kind != sculkKindWater {
			return false
		}
		canSpread := false
		for i := range 6 {
			if sculkCollisionFull(region, sculkOffsetIdx(origin, i)) {
				canSpread = true
				break
			}
		}
		if !canSpread {
			return false
		}
	}

	var cursorBuf [32]sculkCursor
	cursors := cursorBuf[:0]
	for round := 0; round < spreadRounds+growthRounds; round++ {
		for i := 0; i < chargeCount; i++ {
			charge := amountPerCharge
			for charge > 0 && len(cursors) < 32 {
				part := min(charge, 1000)
				cursors = append(cursors, sculkCursor{pos: origin, charge: part, decayDelay: 1})
				charge -= part
			}
		}
		veins := round < spreadRounds
		for attempt := 0; attempt < spreadAttempts; attempt++ {
			cursors = sculkUpdateCursors(region, origin, cursors, random, veins)
		}
		cursors = cursors[:0]
	}
	return true
}

type sculkCursor struct {
	pos         featurePos
	charge      int
	updateDelay int
	decayDelay  int
	facings     uint8
	hasFacings  bool
}

// The world-generation spreader is configured with isWorldGeneration=true,
// which deliberately disables cursor merging in SculkSpreader.updateCursors.
func sculkUpdateCursors(region *featureRegion, origin featurePos, cursors []sculkCursor, random *vanilla.Random, spreadVeins bool) []sculkCursor {
	count := 0
	for i := range cursors {
		cursor := &cursors[i]
		if sculkChessboard(cursor.pos, origin) <= 1024 {
			sculkUpdateCursor(region, origin, cursor, random, spreadVeins)
			if cursor.charge > 0 {
				cursors[count] = *cursor
				count++
			}
		}
	}
	return cursors[:count]
}

func sculkUpdateCursor(region *featureRegion, origin featurePos, c *sculkCursor, random *vanilla.Random, spreadVeins bool) {
	if c.charge <= 0 {
		return
	}
	if c.updateDelay > 0 {
		c.updateDelay--
		return
	}
	kind, faces, wl := sculkNodeState(region, c.pos)
	if spreadVeins && sculkAttemptSpreadVein(region, c.pos, kind, faces, c.facings, c.hasFacings) {
		if kind != sculkKindSculk { // SculkBlock preserves its pre-spread state; other behaviors may change it.
			kind, faces, wl = sculkNodeState(region, c.pos)
		}
	}
	behaviorKind := kind
	switch {
	case kind == sculkKindSculk:
		c.charge = sculkUseSculkCharge(region, c, origin, random)
	case kind == sculkKindVein:
		c.charge = sculkUseVeinCharge(region, c, faces, random, spreadVeins)
	case c.decayDelay <= 0:
		c.charge = 0
	}
	if c.charge <= 0 {
		if kind == sculkKindVein {
			sculkOnDischarged(region, c.pos, faces, wl)
		}
		return
	}
	transfer, tKind, tFaces, ok := sculkMovementPos(region, c.pos, origin, random)
	if ok {
		if kind == sculkKindVein {
			sculkOnDischarged(region, c.pos, faces, wl)
		}
		c.pos = transfer
		kind, faces = tKind, tFaces
	} else {
		if kind == sculkKindVein {
			sculkOnDischarged(region, c.pos, faces, wl)
		}
		c.charge = 0
		return
	}
	if kind == sculkKindSculk || kind == sculkKindVein {
		c.facings, c.hasFacings = faces, true
	}
	if behaviorKind != sculkKindSculk && behaviorKind != sculkKindVein {
		c.decayDelay = max(c.decayDelay-1, 0)
	} else {
		c.decayDelay = 1
	}
	c.updateDelay = 1
}

func sculkUseSculkCharge(region *featureRegion, c *sculkCursor, origin featurePos, random *vanilla.Random) int {
	charge := c.charge
	if charge == 0 || random.NextInt(5) != 0 {
		return charge
	}
	close := sculkDistanceSquared(c.pos, origin) < 1
	if !close && sculkCanPlaceGrowth(region, c.pos) {
		if int(random.NextInt(50)) < charge {
			p := featurePos{c.pos.x, c.pos.y + 1, c.pos.z}
			isShrieker := random.NextInt(11) == 0
			wet := sculkWaterFluid(region, p, nil)
			region.Set(p, sculkGrowthState(region, isShrieker, wet))
		}
		return max(0, charge-50)
	}
	if random.NextInt(10) != 0 {
		return charge
	}
	if close {
		return charge - 1
	}
	return charge - sculkDecayPenalty(c.charge, c.pos, origin)
}

func sculkCanPlaceGrowth(region *featureRegion, pos featurePos) bool {
	above := featurePos{pos.x, pos.y + 1, pos.z}
	kind, _, _ := sculkNodeState(region, above)
	if kind != sculkKindAir && kind != sculkKindWater {
		return false
	}
	count := 0
	for x := int32(-4); x <= 4; x++ {
		for y := int32(0); y <= 2; y++ {
			for z := int32(-4); z <= 4; z++ {
				n := region.stateName(featurePos{pos.x + x, pos.y + y, pos.z + z})
				if blockTagContains("sculk_growth_inhibitors", normalizeResource(n)) {
					count++
					if count > 2 {
						return false
					}
				}
			}
		}
	}
	return true
}

func sculkDecayPenalty(charge int, pos, origin featurePos) int {
	outer := float32(math.Sqrt(float64(sculkDistanceSquared(pos, origin)))) - 1
	factor := min(float32(1), outer*outer/529)
	return max(1, int(float32(charge)*factor*0.5))
}

func sculkUseVeinCharge(region *featureRegion, c *sculkCursor, faces uint8, random *vanilla.Random, spreadVeins bool) int {
	if spreadVeins && sculkAttemptPlaceSculk(region, c.pos, faces, random) {
		return c.charge - 1
	}
	if random.NextInt(5) == 0 {
		return int(float32(c.charge) * 0.5)
	}
	return c.charge
}

// BlockPos.betweenClosed visits X first, then Y, then Z before shuffling.
var sculkMovementOffsets = [...]featurePos{
	{0, -1, -1}, {-1, 0, -1}, {0, 0, -1}, {1, 0, -1}, {0, 1, -1},
	{-1, -1, 0}, {0, -1, 0}, {1, -1, 0}, {-1, 0, 0}, {1, 0, 0},
	{-1, 1, 0}, {0, 1, 0}, {1, 1, 0},
	{0, -1, 1}, {-1, 0, 1}, {0, 0, 1}, {1, 0, 1}, {0, 1, 1},
}

func sculkMovementPos(region *featureRegion, pos, origin featurePos, random *vanilla.Random) (featurePos, uint8, uint8, bool) {
	offsets := sculkMovementOffsets
	for i := len(offsets) - 1; i > 0; i-- {
		j := int(random.NextInt(int32(i + 1)))
		offsets[i], offsets[j] = offsets[j], offsets[i]
	}
	last, lastKind, lastFaces := pos, sculkKindOther, uint8(0)
	moved := false
	for _, offset := range offsets {
		target := featurePos{pos.x + offset.x, pos.y + offset.y, pos.z + offset.z}
		if sculkDistanceXZ(target, origin) > 144 {
			continue
		}
		kind, faces, _ := sculkNodeState(region, target)
		if (kind != sculkKindSculk && kind != sculkKindVein) || !sculkMovementUnobstructed(region, pos, target) {
			continue
		}
		last, lastKind, lastFaces, moved = target, kind, faces, true
		if sculkHasSubstrate(region, target, kind, faces) {
			break
		}
	}
	return last, lastKind, lastFaces, moved
}

func sculkMovementUnobstructed(region *featureRegion, from, to featurePos) bool {
	dx, dy, dz := to.x-from.x, to.y-from.y, to.z-from.z
	if absFeatureInt(dx)+absFeatureInt(dy)+absFeatureInt(dz) == 1 {
		return true
	}
	check := func(dirIdx int) bool {
		return !sculkSturdyFaceAt(region, sculkOffsetIdx(from, dirIdx), dirIdx^1)
	}
	dirY := 0
	if dy >= 0 {
		dirY = 1
	}
	dirZ := 2
	if dz >= 0 {
		dirZ = 3
	}
	dirX := 4
	if dx >= 0 {
		dirX = 5
	}
	if dx == 0 {
		return check(dirY) || check(dirZ)
	}
	if dy == 0 {
		return check(dirX) || check(dirZ)
	}
	return check(dirX) || check(dirY)
}

func sculkHasSubstrate(region *featureRegion, pos featurePos, kind, faces uint8) bool {
	if kind != sculkKindVein {
		return false
	}
	for i := range 6 {
		if faces&(1<<uint(i)) != 0 && sculkIsReplaceable(region, sculkOffsetIdx(pos, i)) {
			return true
		}
	}
	return false
}

func sculkDistanceSquared(a, b featurePos) int {
	dx, dy, dz := int(a.x-b.x), int(a.y-b.y), int(a.z-b.z)
	return dx*dx + dy*dy + dz*dz
}
func sculkDistanceXZ(a, b featurePos) int { dx, dz := int(a.x-b.x), int(a.z-b.z); return dx*dx + dz*dz }
func sculkChessboard(a, b featurePos) int {
	return max(int(absFeatureInt(a.x-b.x)), int(absFeatureInt(a.y-b.y)), int(absFeatureInt(a.z-b.z)))
}
