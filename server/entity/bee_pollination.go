package entity

import (
	"math"
	"slices"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// dropFlower ports Bee.dropFlower.
func (b *beeBehaviour) dropFlower(m *Mob) {
	b.flower, b.flowerCooldown = nil, 20+int(m.Random().NextInt(41))
}

// attractsBees ports Bee.attractsBees: a dry block in #bee_attractive, of a
// sunflower its top half.
func attractsBees(tx *world.Tx, pos cube.Pos) bool {
	b := tx.Block(pos)
	if !beeAttractiveBlock(b) {
		return false
	}
	if _, wet := tx.Liquid(pos); wet {
		return false
	}
	if f, ok := b.(block.DoubleFlower); ok && f.Type == block.Sunflower() {
		return f.UpperPart
	}
	return true
}

// beeAttractiveBlock checks the same dry block as world.CanonicalStateOf
// without decoding its properties for every position in the flower search.
// Blocks that supply their own state or lack a canonical ID need the full lookup.
func beeAttractiveBlock(b world.Block) bool {
	if _, custom := b.(interface{ CanonicalState() world.BlockState }); !custom {
		registry := world.DefaultBlockRegistry
		state := world.NativeState{Block: registry.BlockRuntimeID(b), Liquid: registry.AirRuntimeID()}
		if id := state.CanonicalID(registry); id != 0 {
			in, _ := gamedata.BlockTagContainsID("bee_attractive", id)
			return in
		}
	}
	return blockInTag(b, "bee_attractive")
}

// beeGoToKnownFlowerGoal ports BeeGoToKnownFlowerGoal: a bee that went half a
// minute without nectar flies back to the flower it remembers.
type beeGoToKnownFlowerGoal struct {
	goalFlags
	bee             *beeBehaviour
	travellingTicks int
}

func (g *beeGoToKnownFlowerGoal) CanUse(m *Mob) bool {
	b := g.bee
	return !b.angry() && b.flower != nil && !m.AI.home.set() && b.ticksWithoutNectar > 600 && !beeCloserThan(m, *b.flower, 2)
}

func (g *beeGoToKnownFlowerGoal) CanContinueToUse(m *Mob) bool { return g.CanUse(m) }

func (g *beeGoToKnownFlowerGoal) Start(*Mob) { g.travellingTicks = 0 }

func (g *beeGoToKnownFlowerGoal) Stop(m *Mob) {
	g.travellingTicks = 0
	m.AI.nav.Stop()
	m.AI.nav.ResetMaxVisitedNodesMultiplier()
}

func (g *beeGoToKnownFlowerGoal) Tick(m *Mob) {
	b := g.bee
	if b.flower == nil {
		return
	}
	g.travellingTicks++
	switch {
	case g.travellingTicks > adjustedTickDelay(g, 2400):
		b.dropFlower(m)
	case m.AI.nav.InProgress():
	case tooFarAway(m, *b.flower):
		b.dropFlower(m)
	default:
		b.pathfindRandomlyTowards(m, *b.flower)
	}
}

// beeGrowCropGoal ports BeeGrowCropGoal: a bee carrying nectar now and then
// grows a crop one or two blocks below it, up to ten after pollinating.
type beeGrowCropGoal struct {
	goalFlags
	bee *beeBehaviour
}

func (g *beeGrowCropGoal) CanUse(m *Mob) bool {
	b := g.bee
	if b.angry() || b.crops >= 10 || m.Random().NextFloat() < .3 {
		return false
	}
	return b.hasNectar && b.hiveValid(m)
}

func (g *beeGrowCropGoal) CanContinueToUse(m *Mob) bool { return g.CanUse(m) }

func (g *beeGrowCropGoal) Tick(m *Mob) {
	if m.Random().NextInt(int32(adjustedTickDelay(g, 30))) != 0 {
		return
	}
	for i := 1; i <= 2; i++ {
		pos := m.BlockPos().Sub(cube.Pos{0, i, 0})
		current := m.tx.Block(pos)
		if !blockInTag(current, "bee_growables") {
			continue
		}
		var grown world.Block
		switch c := current.(type) {
		case block.WheatSeeds:
			if c.Growth < 7 {
				c.Growth++
				grown = c
			}
		case block.Carrot:
			if c.Growth < 7 {
				c.Growth++
				grown = c
			}
		case block.Potato:
			if c.Growth < 7 {
				c.Growth++
				grown = c
			}
		case block.BeetrootSeeds:
			if c.Growth < 3 {
				c.Growth++
				grown = c
			}
		case block.TorchflowerCrop:
			if c.Growth < 1 {
				c.Growth++
				grown = c
			}
		case block.PumpkinSeeds:
			if c.Growth < 7 {
				c.Growth++
				grown = c
			}
		case block.MelonSeeds:
			if c.Growth < 7 {
				c.Growth++
				grown = c
			}
		case block.SweetBerries:
			if c.Growth < 3 {
				c.Growth++
				grown = c
			}
		case block.CaveVines:
			if !c.HasBerries() {
				grown = c.WithBerries(pos, m.tx)
			}
		}
		if grown != nil {
			m.tx.AddParticle(pos.Vec3(), particle.BoneMeal{})
			m.tx.SetBlock(pos, grown, nil)
			g.bee.crops++
		}
	}
}

// beeLocateHiveGoal ports BeeLocateHiveGoal: a bee without a hive that
// wants to go home takes the closest hive with room within 20 blocks it did
// not give up on.
type beeLocateHiveGoal struct {
	goalFlags
	bee *beeBehaviour
}

func (g *beeLocateHiveGoal) CanUse(m *Mob) bool {
	b := g.bee
	return !b.angry() && b.hiveCooldown == 0 && b.hive == nil && b.wantsToEnterHive(m)
}

func (g *beeLocateHiveGoal) CanContinueToUse(*Mob) bool { return false }

func (g *beeLocateHiveGoal) Start(m *Mob) {
	b := g.bee
	b.hiveCooldown = 200
	beePos := m.BlockPos()
	var hives []cube.Pos
	for pos, poi := range m.tx.POIs().InRange(beePos, 20) {
		if poi.Type != "minecraft:beehive" && poi.Type != "minecraft:bee_nest" {
			continue
		}
		if home, ok := m.tx.Block(pos).(beeHome); ok && !home.IsFull() {
			hives = append(hives, pos)
		}
	}
	if len(hives) == 0 {
		return
	}
	distSqr := func(pos cube.Pos) int {
		d := pos.Sub(beePos)
		return d[0]*d[0] + d[1]*d[1] + d[2]*d[2]
	}
	slices.SortFunc(hives, func(a, c cube.Pos) int {
		if d := distSqr(a) - distSqr(c); d != 0 {
			return d
		}
		return comparePos(a, c)
	})
	for _, pos := range hives {
		if !b.goToHive.blacklistedHive(pos) {
			b.hive = &pos
			return
		}
	}
	b.goToHive.blacklisted = nil
	b.hive = &hives[0]
}

// comparePos orders block positions by x, then y, then z.
func comparePos(a, b cube.Pos) int {
	for i := range 3 {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

// beePollinateGoal ports BeePollinateGoal: a bee without nectar flies to a
// flower within five blocks it can reach and hovers over it, gathering
// nectar after 20 seconds.
type beePollinateGoal struct {
	goalFlags
	bee                                              *beeBehaviour
	successfulTicks, lastSoundTick, pollinatingTicks int
	pollinating                                      bool
	hoverPos                                         *mgl64.Vec3
	unreachable                                      map[cube.Pos]int64
}

func (g *beePollinateGoal) CanUse(m *Mob) bool {
	b := g.bee
	if b.angry() || b.flowerCooldown > 0 || b.hasNectar || m.tx.Raining() {
		return false
	}
	pos, ok := g.findNearbyFlower(m)
	if !ok {
		b.flowerCooldown = 20 + int(m.Random().NextInt(41))
		return false
	}
	b.flower = &pos
	m.AI.nav.MoveToPos(m, float64(pos.X())+.5, float64(pos.Y())+.5, float64(pos.Z())+.5, 1.2)
	return true
}

func (g *beePollinateGoal) CanContinueToUse(m *Mob) bool {
	b := g.bee
	if b.angry() || !g.pollinating || b.flower == nil || m.tx.Raining() {
		return false
	}
	if g.successfulTicks > 400 {
		return m.Random().NextFloat() < .2
	}
	return true
}

func (g *beePollinateGoal) RequiresUpdateEveryTick() bool { return true }

func (g *beePollinateGoal) Start(*Mob) {
	g.successfulTicks, g.pollinatingTicks, g.lastSoundTick = 0, 0, 0
	g.pollinating = true
	g.bee.ticksWithoutNectar = 0
}

func (g *beePollinateGoal) Stop(m *Mob) {
	if g.successfulTicks > 400 {
		// Bee.setHasNectar.
		g.bee.hasNectar, g.bee.ticksWithoutNectar = true, 0
	}
	g.pollinating = false
	m.AI.nav.Stop()
	g.bee.flowerCooldown = 200
}

func (g *beePollinateGoal) Tick(m *Mob) {
	b := g.bee
	if b.flower == nil {
		return
	}
	g.pollinatingTicks++
	if g.pollinatingTicks > 600 {
		b.dropFlower(m)
		g.pollinating = false
		b.flowerCooldown = 200
		return
	}
	flowerPos := mgl64.Vec3{float64(b.flower.X()) + .5, float64(b.flower.Y()) + float64(float32(.6)), float64(b.flower.Z()) + .5}
	if flowerPos.Sub(m.data.Pos).Len() > 1 {
		g.hoverPos = &flowerPos
		g.setWantedPos(m)
		return
	}
	if g.hoverPos == nil {
		g.hoverPos = &flowerPos
	}
	arrived := m.data.Pos.Sub(*g.hoverPos).Len() <= .1
	if !arrived && g.pollinatingTicks > 600 {
		b.dropFlower(m)
		return
	}
	setWanted := true
	if arrived {
		r := m.Random()
		if r.NextInt(25) == 0 {
			// BeePollinateGoal.getOffset.
			offset := func() float64 { return float64((r.NextFloat()*2 - 1) * float32(1.0/3)) }
			x := flowerPos[0] + offset()
			hover := mgl64.Vec3{x, flowerPos[1], flowerPos[2] + offset()}
			g.hoverPos = &hover
			m.AI.nav.Stop()
		} else {
			setWanted = false
		}
		m.AI.look.SetLookAt(m, flowerPos[0], flowerPos[1], flowerPos[2])
	}
	if setWanted {
		g.setWantedPos(m)
	}
	g.successfulTicks++
	if m.Random().NextFloat() < .05 && g.successfulTicks > g.lastSoundTick+60 {
		g.lastSoundTick = g.successfulTicks
		m.tx.PlaySound(m.data.Pos, sound.Custom{Name: "entity.bee.pollinate", Volume: 1, Pitch: 1})
	}
}

func (g *beePollinateGoal) setWantedPos(m *Mob) {
	m.AI.move.SetWantedPosition(g.hoverPos[0], g.hoverPos[1], g.hoverPos[2], float64(float32(.35)))
}

// findNearbyFlower ports BeePollinateGoal.findNearbyFlower: the first flower
// by Manhattan distance within five blocks the bee finds a path to, skipping
// flowers it could not reach in the last half minute.
func (g *beePollinateGoal) findNearbyFlower(m *Mob) (cube.Pos, bool) {
	now := m.GameTime()
	cache := make(map[cube.Pos]int64, len(g.unreachable))
	found, ok := cube.Pos{}, false
	manhattanOrdered(m.BlockPos(), 5, 5, 5, 15, func(pos cube.Pos) bool {
		if !attractsBees(m.tx, pos) {
			return true
		}
		if until, ok := g.unreachable[pos]; ok && now < until {
			cache[pos] = until
			return true
		}
		if path := m.AI.nav.CreatePath(m, pos, 1); path != nil && path.CanReach() {
			found, ok = pos, true
			return false
		}
		cache[pos] = now + 600
		return true
	})
	g.unreachable = cache
	return found, ok
}

// manhattanOrdered ports BlockPos.manhattanOrdered: the blocks within reach of
// origin on each axis, by Manhattan distance up to maxDepth, until visit
// returns false.
func manhattanOrdered(origin cube.Pos, reachX, reachY, reachZ, maxDepth int, visit func(cube.Pos) bool) {
	for depth := 0; depth <= maxDepth; depth++ {
		maxX := min(reachX, depth)
		for x := -maxX; x <= maxX; x++ {
			maxY := min(reachY, depth-absInt(x))
			for y := -maxY; y <= maxY; y++ {
				z := depth - absInt(x) - absInt(y)
				if z > reachZ {
					continue
				}
				if !visit(origin.Add(cube.Pos{x, y, z})) {
					return
				}
				if z != 0 && !visit(origin.Add(cube.Pos{x, y, -z})) {
					return
				}
			}
		}
	}
}

// beeWanderGoal ports BeeWanderGoal: an idle bee flies to a spot ahead of
// it, or towards its hive when it strayed far from it.
type beeWanderGoal struct {
	goalFlags
	bee *beeBehaviour
}

func (g *beeWanderGoal) CanUse(m *Mob) bool { return m.AI.nav.IsDone() && m.Random().NextInt(10) == 0 }

func (g *beeWanderGoal) CanContinueToUse(m *Mob) bool { return m.AI.nav.InProgress() }

func (g *beeWanderGoal) Start(m *Mob) {
	b := g.bee
	dir := m.data.Rot.Vec3()
	threshold := 24.0
	if b.hive == nil && b.flower == nil {
		threshold = 32
	}
	if b.hiveValid(m) && !beeCloserThan(m, *b.hive, threshold) {
		dir = b.hive.Vec3Centre().Sub(m.data.Pos).Normalize()
	}
	pos, ok := hoverRandomPos(m, 8, 7, dir[0], dir[2], math.Pi/2, 3, 1)
	if !ok {
		pos, ok = airAndWaterRandomPos(m, 8, 4, -2, dir[0], dir[2], math.Pi/2)
	}
	if ok {
		m.AI.nav.MoveTo(m, m.AI.nav.CreatePath(m, cube.PosFromVec3(pos), 1), 1)
	}
}

// beeValidateGoal ports ValidateHiveGoal and ValidateFlowerGoal: a calm bee
// checks every second or two that its hive or flower is still there.
type beeValidateGoal struct {
	goalFlags
	bee      *beeBehaviour
	cooldown int
	lastTick int64
	validate func(m *Mob)
}

func (g *beeValidateGoal) CanUse(m *Mob) bool {
	return !g.bee.angry() && m.GameTime() > g.lastTick+int64(g.cooldown)
}

func (g *beeValidateGoal) CanContinueToUse(*Mob) bool { return false }

func (g *beeValidateGoal) Start(m *Mob) {
	g.validate(m)
	g.lastTick = m.GameTime()
}

// validateHive drops a loaded hive that is gone.
func (b *beeBehaviour) validateHive(m *Mob) {
	if b.hive == nil {
		return
	}
	if _, loaded := m.tx.BlockLoaded(*b.hive); loaded && !b.hiveValid(m) {
		b.dropHive()
	}
}

// validateFlower drops a loaded flower that is gone.
func (b *beeBehaviour) validateFlower(m *Mob) {
	if b.flower == nil {
		return
	}
	if _, loaded := m.tx.BlockLoaded(*b.flower); loaded && !attractsBees(m.tx, *b.flower) {
		b.dropFlower(m)
	}
}
