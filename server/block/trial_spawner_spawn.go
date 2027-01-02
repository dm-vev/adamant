package block

import (
	"maps"
	"math"
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// spawnMob ports TrialSpawner.spawnMob and returns the actor unique ID of the
// mob spawned.
func (t *trialSpawnerTick) spawnMob() (int64, bool) {
	spawnData := t.nextSpawnData()
	entity, _ := spawnData["entity"].(map[string]any)
	id, _ := entity["id"].(string)
	conf := t.tx.World().EntityRegistry().Config()
	typ, ok := t.tx.World().EntityRegistry().Lookup(id)
	if id == "" || !ok || conf.SpawnMobFromNBT == nil {
		return 0, false
	}
	r := t.random
	spawnPos, ok := trialVec3(entity["Pos"])
	if !ok {
		spawnRange := float64(t.s.config().spawnRange)
		spawnPos = mgl64.Vec3{
			float64(t.pos.X()) + (r.NextDouble()-r.NextDouble())*spawnRange + 0.5,
			float64(t.pos.Y() + int(r.NextInt(3)) - 1),
			float64(t.pos.Z()) + (r.NextDouble()-r.NextDouble())*spawnRange + 0.5,
		}
	}
	if !trialNoBlockCollision(t.tx, typ.BBox(nil).Translate(spawnPos)) || !trialLineOfSight(t.tx, spawnPos, t.pos) {
		return 0, false
	}
	// A mob spawned from nothing but its id is finalised like a natural spawn.
	unconfigured := len(entity) == 1
	data := maps.Clone(entity)
	data["PersistenceRequired"] = byte(1)
	opts := world.EntitySpawnOpts{
		Position:       spawnPos,
		Rotation:       cube.Rotation{float64(r.NextFloat()) * 360, 0},
		SpawnReason:    "trial_spawner",
		SpawnSeed:      r.NextLong(),
		SpawnData:      spawnData,
		SpawnFinalized: !unconfigured,
	}
	handle := conf.SpawnMobFromNBT(t.tx.World().EntityRegistry(), id, opts, data)
	if handle == nil {
		return 0, false
	}
	e := t.tx.AddEntity(handle)
	mobPos := cube.PosFromVec3(spawnPos)
	t.tx.AddParticle(t.pos.Vec3(), particle.TrialSpawnerSpawning{Ominous: t.s.Ominous})
	t.tx.AddParticle(mobPos.Vec3(), particle.TrialSpawnerSpawning{Ominous: t.s.Ominous})
	t.tx.PlaySound(mobPos.Vec3(), sound.Custom{Name: "block.trial_spawner.spawn_mob", Volume: 1, Pitch: 1})
	return e.H().UniqueID(), true
}

// ejectReward ports TrialSpawner.ejectReward.
func (t *trialSpawnerTick) ejectReward(table string) {
	random := vanilla.NewLegacyRandom(rand.Int64())
	stacks, err := loot.Generate(table, 0, loot.Context{Random: &random, Tx: t.tx, Origin: t.pos.Vec3Centre()})
	if err != nil || len(stacks) == 0 {
		return
	}
	for _, s := range stacks {
		ejectTrialItem(t.tx, s, t.pos)
	}
	t.tx.AddParticle(t.pos.Vec3(), particle.TrialSpawnerEjecting{})
	t.tx.PlaySound(t.pos.Vec3Centre(), sound.Custom{Name: "block.trial_spawner.eject_item", Volume: 1, Pitch: 1})
}

// spawnOminousItemSpawner ports the ominous item spawners an active ominous
// trial spawner drops above its players and mobs.
func (t *trialSpawnerTick) spawnOminousItemSpawner() {
	d := t.s.data
	stack := t.dispensedItem()
	if stack.Empty() || t.tick < d.cooldownEndsAt {
		return
	}
	pos, ok := t.itemSpawnerPosition()
	if !ok {
		return
	}
	factory := t.tx.World().EntityRegistry().Config().OminousItemSpawner
	if factory == nil {
		return
	}
	r := t.random
	delay := int64(60 + r.NextInt(61))
	t.tx.AddEntity(factory(world.EntitySpawnOpts{Position: pos, SpawnReason: "trial_spawner"}, stack, delay))
	pitch := float64((r.NextFloat()-r.NextFloat())*0.2 + 1)
	t.tx.PlaySound(pos, sound.Custom{Name: "block.trial_spawner.spawn_item_begin", Volume: 1, Pitch: pitch})
	d.cooldownEndsAt = t.tick + trialItemSpawnerDelay
	t.dirty = true
}

// dispensedItem picks one of the items an ominous spawner drops, weighted by
// how many of it its loot table rolled for the spawner's area.
func (t *trialSpawnerTick) dispensedItem() item.Stack {
	d := t.s.data
	if d.dispensing == nil {
		p := t.pos
		low := cube.Pos{
			int(math.Floor(float64(float32(p.X()) / 30))),
			int(math.Floor(float64(float32(p.Y()) / 20))),
			int(math.Floor(float64(float32(p.Z()) / 30))),
		}
		seed := t.tx.World().Seed() + blockPosLong(low)
		stacks, _ := loot.Generate(t.s.config().itemsToDropWhenOminous, seed, loot.Context{Tx: t.tx, Origin: p.Vec3Centre()})
		d.dispensing = make([]trialDispensedItem, 0, len(stacks))
		for _, s := range stacks {
			d.dispensing = append(d.dispensing, trialDispensedItem{stack: s.Grow(1 - s.Count()), weight: s.Count()})
		}
	}
	total := 0
	for _, entry := range d.dispensing {
		total += entry.weight
	}
	if total <= 0 {
		return item.Stack{}
	}
	selection := int(t.random.NextInt(int32(total)))
	for _, entry := range d.dispensing {
		if selection -= entry.weight; selection < 0 {
			return entry.stack
		}
	}
	return item.Stack{}
}

// itemSpawnerPosition returns where to drop an ominous item spawner: above a
// random registered player or tracked mob near the spawner.
func (t *trialSpawnerTick) itemSpawnerPosition() (mgl64.Vec3, bool) {
	d := t.s.data
	r := float64(d.requiredPlayerRange)
	centre := t.pos.Vec3Centre()
	var players, mobs []world.Entity
	for p := range t.tx.Players() {
		if !containsID(d.players, p.H().UniqueID()) || p.Position().Sub(centre).LenSqr() > r*r {
			continue
		}
		if mode, ok := p.(interface{ GameMode() world.GameMode }); ok && (mode.GameMode() == world.GameModeCreative || mode.GameMode() == world.GameModeSpectator) {
			continue
		}
		if dead, ok := p.(interface{ Dead() bool }); ok && dead.Dead() {
			continue
		}
		players = append(players, p)
	}
	if len(players) == 0 {
		return mgl64.Vec3{}, false
	}
	for _, id := range d.mobs {
		if e, ok := t.tx.EntityByUniqueID(id); ok && e.Position().Sub(centre).LenSqr() <= r*r {
			if dead, ok := e.(interface{ Dead() bool }); !ok || !dead.Dead() {
				mobs = append(mobs, e)
			}
		}
	}
	eligible := players
	if t.random.NextBoolean() {
		eligible = mobs
	}
	if len(eligible) == 0 {
		return mgl64.Vec3{}, false
	}
	target := eligible[0]
	if len(eligible) > 1 {
		target = eligible[t.random.NextInt(int32(len(eligible)))]
	}
	from := target.Position()
	to := from.Add(mgl64.Vec3{0, target.H().Type().BBox(target).Height() + 2 + float64(t.random.NextInt(4))})
	hit := cube.PosFromVec3(to)
	trace.TraverseBlocks(from, to, func(p cube.Pos) bool {
		b, loaded := t.tx.BlockLoaded(p)
		if !loaded {
			hit = p
			return false
		}
		if _, ok := trace.BlockIntercept(p, t.tx, b, from, to, trace.CollisionShape); ok {
			hit = p
			return false
		}
		return true
	})
	below := hit.Vec3Centre().Sub(mgl64.Vec3{0, 1})
	belowPos := cube.PosFromVec3(below)
	belowBlock, loaded := t.tx.BlockLoaded(belowPos)
	if !loaded || len(belowBlock.Model().BBox(belowPos, t.tx)) != 0 {
		return mgl64.Vec3{}, false
	}
	return below, true
}

// trialNoBlockCollision reports if no block collides with the box, as Java's
// noCollision checks the spawn box of a mob.
func trialNoBlockCollision(tx *world.Tx, box cube.BBox) bool {
	for x := int(math.Floor(box.Min()[0])); x <= int(math.Floor(box.Max()[0])); x++ {
		for y := int(math.Floor(box.Min()[1])) - 1; y <= int(math.Floor(box.Max()[1])); y++ {
			for z := int(math.Floor(box.Min()[2])); z <= int(math.Floor(box.Max()[2])); z++ {
				pos := cube.Pos{x, y, z}
				b, ok := tx.BlockLoaded(pos)
				if !ok {
					return false
				}
				for _, bb := range b.Model().BBox(pos, tx) {
					if bb.Translate(pos.Vec3()).IntersectsWith(box) {
						return false
					}
				}
			}
		}
	}
	return true
}

// trialVec3 reads a position saved as a list of three numbers.
func trialVec3(v any) (mgl64.Vec3, bool) {
	const maxTrialCoord = 30_000_000.0
	// The binary decoder specialises lists of ints and longs.
	switch pos := v.(type) {
	case []int32:
		if len(pos) == 3 {
			out := mgl64.Vec3{float64(pos[0]), float64(pos[1]), float64(pos[2])}
			if math.Abs(out[0]) > maxTrialCoord || math.Abs(out[1]) > maxTrialCoord || math.Abs(out[2]) > maxTrialCoord {
				return mgl64.Vec3{}, false
			}
			return out, true
		}
	case []int64:
		if len(pos) == 3 {
			out := mgl64.Vec3{float64(pos[0]), float64(pos[1]), float64(pos[2])}
			if math.Abs(out[0]) > maxTrialCoord || math.Abs(out[1]) > maxTrialCoord || math.Abs(out[2]) > maxTrialCoord {
				return mgl64.Vec3{}, false
			}
			return out, true
		}
	}
	values, ok := v.([]any)
	if !ok || len(values) != 3 {
		return mgl64.Vec3{}, false
	}
	var out mgl64.Vec3
	for i, value := range values {
		n, ok := trialNumber(value)
		if !ok || math.Abs(n) > maxTrialCoord {
			return mgl64.Vec3{}, false
		}
		out[i] = n
	}
	return out, true
}
