package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"math"
	"math/rand/v2"
	"reflect"
	"sync"
	"time"
)

// ExplosionConfig is the configuration for an explosion. The sound, particle, item drop chance and more can all be
// configured through this configuration. The position and size come from the world.ExplosionSource passed to Explode.
type ExplosionConfig struct {
	// RandSource is the source to use for the explosion "randomness". If set
	// to nil, RandSource defaults to a `rand.PCG`source seeded with
	// `time.Now().UnixNano()`.
	RandSource rand.Source
	// SpawnFire will cause the explosion to randomly start fires in 1/3 of all destroyed air blocks that are
	// above opaque blocks.
	SpawnFire bool
	// NoBlockDamage preserves blocks and suppresses fire while retaining entity
	// damage, knockback, sound and particles (Java's NONE interaction).
	NoBlockDamage bool
	// SuppressUnderwaterImpact prevents the explosion from affecting entities through liquid layers. Bedrock Edition
	// applies this to every explosion.
	SuppressUnderwaterImpact bool
	// ItemDropChance specifies how item drops should be handled. By default,
	// it follows the explosion's *_explosion_drop_decay gamerule: 1/Size with
	// decay, otherwise every block drops. If negative, no items will be dropped
	// by the explosion. If set to 1 or higher, all items are dropped.
	ItemDropChance float64

	// Sound is the sound to play when the explosion is created. If set to nil, this will default to the sound of a
	// regular explosion.
	Sound world.Sound
	// Particle is the particle to spawn when the explosion is created. If set to nil, this will default to the particle
	// of a regular huge explosion.
	Particle world.Particle
}

// ExplodableEntity represents an entity that can be exploded.
type ExplodableEntity interface {
	// Explode is called when an explosion occurs. The entity can react using the source and impact provided.
	Explode(src world.ExplosionSource, impact float64)
}

// Explodable represents a block that can be exploded.
type Explodable interface {
	// Explode is called when an explosion occurs. The block can react using the source passed.
	Explode(src world.ExplosionSource, pos cube.Pos, tx *world.Tx)
}

// ExplosionHitHandler runs before an explosion removes a block or rolls its drops.
type ExplosionHitHandler interface {
	OnExplosionHit(src world.ExplosionSource, pos cube.Pos, tx *world.Tx)
}

type explosionBlockInfo struct {
	resistance float64
	flags      uint8
}

const (
	explosionBlockResists uint8 = 1 << iota
	explosionBlockStopsRay
	explosionBlockAffected
)

// rays ...
var rays = make([]mgl64.Vec3, 0, 1352)

// lockedSource serializes access to a rand.Source to avoid data races when a
// source is shared across concurrent explosions.
type lockedSource struct {
	mu  *sync.Mutex
	src rand.Source
}

func (s *lockedSource) Uint64() uint64 {
	s.mu.Lock()
	value := s.src.Uint64()
	s.mu.Unlock()
	return value
}

// Source locks are striped by identity so explosions sharing a source share a
// lock without retaining every source forever or serialising unrelated sources.
var randSourceLocks [256]sync.Mutex

func lockRandSource(src rand.Source) rand.Source {
	if _, ok := src.(*lockedSource); ok {
		return src
	}
	v := reflect.ValueOf(src)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return &lockedSource{mu: &randSourceLocks[0], src: src}
	}
	return &lockedSource{mu: &randSourceLocks[(v.Pointer()>>3)%uintptr(len(randSourceLocks))], src: src}
}

// init ...
func init() {
	for x := 0.0; x < 16; x++ {
		for y := 0.0; y < 16; y++ {
			for z := 0.0; z < 16; z++ {
				if x != 0 && x != 15 && y != 0 && y != 15 && z != 0 && z != 15 {
					continue
				}
				rays = append(rays, mgl64.Vec3{x/15*2 - 1, y/15*2 - 1, z/15*2 - 1}.Normalize().Mul(0.3))
			}
		}
	}
}

func emitExplosionEvent(tx *world.Tx, src world.ExplosionSource, entities *[]world.Entity, blocks *[]cube.Pos, dropChance *float64, spawnFire *bool) bool {
	ctx := tx.Event()
	if tx.World().Handler().HandleExplosion(ctx, src, entities, blocks, dropChance, spawnFire); ctx.Cancelled() {
		return false
	}
	bus := tx.Events()
	if !event.HasListeners[world.ExplosionEvent](bus) {
		return true
	}
	ev := world.ExplosionEvent{
		Tx:             tx,
		Source:         src,
		Entities:       *entities,
		Blocks:         *blocks,
		ItemDropChance: *dropChance,
		SpawnFire:      *spawnFire,
	}
	if !event.Emit(bus, &ev) {
		return false
	}
	*entities, *blocks, *dropChance, *spawnFire = ev.Entities, ev.Blocks, ev.ItemDropChance, ev.SpawnFire
	return true
}

// Explode performs the explosion as specified by the configuration.
func (c ExplosionConfig) Explode(tx *world.Tx, src world.ExplosionSource) {
	if tx == nil || tx.Closed() {
		return
	}
	src = world.SnapshotExplosionSource(src)
	if c.Sound == nil {
		c.Sound = sound.Explosion{}
	}
	if c.Particle == nil {
		c.Particle = particle.HugeExplosion{}
	}
	if c.RandSource == nil {
		t := uint64(time.Now().UnixNano())
		c.RandSource = rand.NewPCG(t, t)
	} else {
		c.RandSource = lockRandSource(c.RandSource)
	}
	size, explosionPos, ok := validExplosionSource(src)
	if !ok {
		return
	}
	if c.ItemDropChance == 0 {
		c.ItemDropChance = 1
		if explosionDropDecay(tx.World(), src) {
			c.ItemDropChance = 1.0 / size
		}
	}

	r, d := rand.New(c.RandSource), size*2
	box := cube.Box(
		math.Floor(explosionPos[0]-d-1), math.Floor(explosionPos[1]-d-1), math.Floor(explosionPos[2]-d-1),
		math.Ceil(explosionPos[0]+d+1), math.Ceil(explosionPos[1]+d+1), math.Ceil(explosionPos[2]+d+1),
	)

	// Level.getEntities(source, box): the exploding entity itself is not
	// affected by its own explosion.
	var sourceHandle *world.EntityHandle
	if es, ok := src.(world.EntityExplosionSource); ok && es.Entity != nil {
		sourceHandle = es.Entity.H()
	}
	affectedEntities := make([]world.Entity, 0, 32)
	for e := range tx.EntitiesWithin(box.Grow(2)) {
		if sourceHandle != nil && e.H() == sourceHandle {
			continue
		}
		if e.Position().Sub(explosionPos).Len() > d {
			continue
		}

		affectedEntities = append(affectedEntities, e)
	}

	var affectedBlocks []cube.Pos
	if !c.NoBlockDamage {
		estimatedBlocks := max(32, min(4096, int(size*size*size*16)))
		if _, ok := tx.Liquid(cube.PosFromVec3(explosionPos)); ok {
			estimatedBlocks = 32
		}
		affectedBlocks = explosionRayBlocks(tx, explosionPos, size, r, make([]cube.Pos, 0, estimatedBlocks), nil)
	}

	spawnFire := c.SpawnFire && !c.NoBlockDamage
	itemDropChance := c.ItemDropChance
	if !emitExplosionEvent(tx, src, &affectedEntities, &affectedBlocks, &itemDropChance, &spawnFire) {
		return
	}
	if c.NoBlockDamage {
		affectedBlocks = nil
		spawnFire = false
	}

	for _, e := range affectedEntities {
		explodable, ok := e.(ExplodableEntity)
		if !ok {
			continue
		}
		impact := (1 - e.Position().Sub(explosionPos).Len()/d) * c.exposure(tx, explosionPos, e)
		if c.SuppressUnderwaterImpact && impact <= 0 {
			continue
		}
		explodable.Explode(src, impact)
	}

	blast := make(map[cube.Pos]struct{}, len(affectedBlocks))
	for _, pos := range affectedBlocks {
		blast[pos] = struct{}{}
	}
	for _, pos := range affectedBlocks {
		bl := tx.Block(pos)
		if hit, ok := bl.(ExplosionHitHandler); ok {
			hit.OnExplosionHit(src, pos, tx)
		}
		if explodable, ok := bl.(Explodable); ok {
			explodable.Explode(src, pos, tx)
		} else if breakable, ok := bl.(Breakable); ok {
			// Clear the block first so break handlers see the post-break world. Redstone updates rely on this ordering.
			tx.SetBlock(pos, nil, nil)
			drops := explosionBlockDrops(bl, breakable, pos, tx, itemDropChance, r)
			breakHandler := breakable.BreakInfo().BreakHandler
			if breakHandler != nil {
				breakHandler(pos, tx, nil)
			}
			for _, drop := range drops {
				dropItem(tx, drop, pos.Vec3Centre())
			}
			removeDependents(pos, tx, blast)
		} else if _, ok := bl.(Fire); ok {
			tx.SetBlock(pos, nil, nil)
		}
	}

	if spawnFire {
		for _, pos := range affectedBlocks {
			if r.IntN(3) == 0 {
				below := pos.Side(cube.FaceDown)
				if _, ok := tx.Block(pos).(Air); ok && tx.Block(below).Model().FaceSolid(below, cube.FaceUp, tx) {
					Fire{}.Start(tx, pos)
				}
			}
		}
	}

	tx.AddParticle(explosionPos, c.Particle)
	tx.PlaySound(explosionPos, c.Sound)
}

func explosionBlockDrops(bl world.Block, breakable Breakable, pos cube.Pos, tx *world.Tx, itemDropChance float64, r *rand.Rand) []item.Stack {
	if source, ok := bl.(interface {
		SourceDrops(cube.Pos, *world.Tx, item.Stack, world.Entity, float64) []item.Stack
	}); ok {
		if itemDropChance > 0 {
			radius := 0.0
			if itemDropChance < 1 {
				radius = 1 / itemDropChance
			}
			return source.SourceDrops(pos, tx, item.Stack{}, nil, radius)
		}
		return nil
	}
	if _, isShulker := bl.(ShulkerBox); isShulker {
		if itemDropChance >= 0 {
			return breakable.BreakInfo().Drops(item.ToolNone{}, nil)
		}
		return nil
	}
	if lectern, isLectern := bl.(Lectern); isLectern {
		var drops []item.Stack
		if itemDropChance > r.Float64() {
			drops = append(drops, item.NewStack(Lectern{}, 1))
		}
		if !lectern.Book.Empty() && itemDropChance >= 0 {
			drops = append(drops, lectern.Book)
		}
		return drops
	}
	if itemDropChance > r.Float64() {
		return breakable.BreakInfo().Drops(item.ToolNone{}, nil)
	}
	return nil
}

// explosionRayBlocks ports ServerExplosion.calculateExplodedPositions: the
// blocks the rays of an explosion of the size passed reach before the blocks
// on their way take their force. immune, if set, reports blocks no explosion
// passes, as the immune blocks of SimpleExplosionDamageCalculator.
func explosionRayBlocks(tx *world.Tx, explosionPos mgl64.Vec3, size float64, r *rand.Rand, affected []cube.Pos, immune func(world.Block) bool) []cube.Pos {
	if !(size > 0) || math.IsNaN(size) || math.IsInf(size, 0) {
		return affected
	}
	blockCache := make(map[cube.Pos]explosionBlockInfo, cap(affected))
	for _, ray := range rays {
		pos := explosionPos
		for blastForce := size * (0.7 + r.Float64()*0.6); blastForce > 0.0; blastForce -= 0.225 {
			current := cube.PosFromVec3(pos)
			info, ok := blockCache[current]
			if !ok {
				currentBlock, loaded := tx.BlockLoaded(current)
				if !loaded {
					info.flags = explosionBlockStopsRay
				} else if l, ok := tx.Liquid(current); ok {
					info.resistance = l.BlastResistance()
					info.flags = explosionBlockResists
				} else if i, ok := currentBlock.(Breakable); ok {
					info.resistance = i.BreakInfo().BlastResistance
					info.flags = explosionBlockResists
				} else {
					switch currentBlock.(type) {
					case Fire:
						info.resistance = 0
						info.flags = explosionBlockResists
					case Air, Light, StructureVoid:
					default:
						info.flags = explosionBlockStopsRay
					}
				}
				if loaded && immune != nil && immune(currentBlock) {
					info.resistance, info.flags = 3600000, explosionBlockResists
				}
				blockCache[current] = info
			}
			if info.flags&explosionBlockStopsRay != 0 {
				break
			}
			pos = pos.Add(ray)
			if info.flags&explosionBlockResists != 0 {
				blastForce -= (info.resistance + 0.3) * 0.3
			}
			if blastForce > 0 && info.flags&explosionBlockAffected == 0 {
				info.flags |= explosionBlockAffected
				blockCache[current] = info
				affected = append(affected, current)
			}
		}
	}
	return affected
}

// TriggerExplosionBlocks returns the blocks an explosion of the radius passed
// at center reaches, for explosions with the TRIGGER interaction such as
// those of wind charges, which pass no block of blocks_wind_charge_explosions.
func TriggerExplosionBlocks(tx *world.Tx, center mgl64.Vec3, radius float64) []cube.Pos {
	t := uint64(time.Now().UnixNano())
	return explosionRayBlocks(tx, center, radius, rand.New(rand.NewPCG(t, t)), nil, func(b world.Block) bool {
		state, err := world.CanonicalStateOf(b)
		if err != nil {
			return false
		}
		in, _ := gamedata.BlockTagContains("minecraft:blocks_wind_charge_explosions", state.Name)
		return in
	})
}

// explosionDropDecay ports ServerLevel.explode's interaction mapping: TNT and
// TNT minecarts follow tnt_explosion_drop_decay, end crystals and blocks
// (beds, respawn anchors) follow block_explosion_drop_decay, and other
// entities (creepers, fireballs, wither skulls) mob_explosion_drop_decay.
func explosionDropDecay(w *world.World, src world.ExplosionSource) bool {
	var e world.Entity
	switch s := src.(type) {
	case world.EntityExplosionSource:
		e = s.Entity
	case *world.EntityExplosionSource:
		e = s.Entity
	}
	if e == nil {
		return w.GameRuleBool("block_explosion_drop_decay")
	}
	switch e.H().Type().EncodeEntity() {
	case "minecraft:tnt", "minecraft:tnt_minecart":
		return w.GameRuleBool("tnt_explosion_drop_decay")
	case "minecraft:ender_crystal":
		return w.GameRuleBool("block_explosion_drop_decay")
	}
	return w.GameRuleBool("mob_explosion_drop_decay")
}

// exposure returns the exposure of an explosion to an entity, used to calculate the impact of an explosion.
func (c ExplosionConfig) exposure(tx *world.Tx, origin mgl64.Vec3, e world.Entity) float64 {
	return c.boxExposure(tx, origin, e.H().Type().BBox(e).Translate(e.Position()))
}

// ExplosionSeenPercent returns the share of a box an explosion at origin
// sees, as ServerExplosion.getSeenPercent. Entities made of parts, as the
// ender dragon, use it for each part.
func ExplosionSeenPercent(tx *world.Tx, origin mgl64.Vec3, box cube.BBox) float64 {
	return ExplosionConfig{}.boxExposure(tx, origin, box)
}

func (c ExplosionConfig) boxExposure(tx *world.Tx, origin mgl64.Vec3, box cube.BBox) float64 {
	boxMin, boxMax := box.Min(), box.Max()
	diff := boxMax.Sub(boxMin).Mul(2.0).Add(mgl64.Vec3{1, 1, 1})

	step := mgl64.Vec3{1.0 / diff[0], 1.0 / diff[1], 1.0 / diff[2]}
	for axis := range 3 {
		if !(step[axis] > 0.0) || math.IsNaN(step[axis]) || math.IsInf(step[axis], 0) {
			return 0.0
		}
	}
	const maxAxisSamples = 64
	const maxTotalSamples = 4096
	for axis := range 3 {
		if 1.0/step[axis] > maxAxisSamples {
			step[axis] = 1.0 / maxAxisSamples
		}
	}

	xOffset := (1.0 - math.Floor(diff[0])/diff[0]) / 2.0
	zOffset := (1.0 - math.Floor(diff[2])/diff[2]) / 2.0

	var checks, misses float64
	for x := 0.0; x <= 1.0; x += step[0] {
		for y := 0.0; y <= 1.0; y += step[1] {
			for z := 0.0; z <= 1.0; z += step[2] {
				if checks >= maxTotalSamples {
					return misses / checks
				}
				point := mgl64.Vec3{
					lerp(x, boxMin[0], boxMax[0]) + xOffset,
					lerp(y, boxMin[1], boxMax[1]),
					lerp(z, boxMin[2], boxMax[2]) + zOffset,
				}
				// The ray is cast from the point to the explosion, as Level.clip
				// in getSeenPercent, so that a point resting on a block
				// does not see that block.
				var collided bool
				trace.TraverseBlocks(point, origin, func(pos cube.Pos) (cont bool) {
					b, loaded := tx.BlockLoaded(pos)
					if !loaded {
						return false
					}
					if c.SuppressUnderwaterImpact {
						if _, liquid := tx.Liquid(pos); liquid {
							collided = true
							return false
						}
					}
					_, collided = trace.BlockIntercept(pos, tx, b, point, origin, trace.CollisionShape)
					return !collided
				})

				if !collided {
					misses++
				}
				checks++
			}
		}
	}
	if checks == 0 {
		return 0.0
	}
	return misses / checks
}

func validExplosionSource(src world.ExplosionSource) (float64, mgl64.Vec3, bool) {
	size, pos := src.Size(), src.Position()
	if !(size > 0) || math.IsNaN(size) || math.IsInf(size, 0) ||
		math.IsNaN(pos[0]) || math.IsInf(pos[0], 0) ||
		math.IsNaN(pos[1]) || math.IsInf(pos[1], 0) ||
		math.IsNaN(pos[2]) || math.IsInf(pos[2], 0) {
		return 0, mgl64.Vec3{}, false
	}
	const maxExplosionSize = 128.0
	return min(size, maxExplosionSize), pos, true
}

// lerp returns the linear interpolation between a and b at t.
func lerp(a, b, t float64) float64 {
	return b + a*(t-b)
}

// removeDependents removes the blocks in the blast of an explosion that depended on the block at the position passed.
// Neighbour updates only run at the end of a tick, so the other half of a block such as a door or a bed would still be
// standing when the explosion reaches it and would drop a second item of its own.
func removeDependents(pos cube.Pos, tx *world.Tx, blast map[cube.Pos]struct{}) {
	var visited map[cube.Pos]struct{}
	queue := []cube.Pos{pos}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		cur.Neighbours(func(neighbour cube.Pos) {
			if _, ok := blast[neighbour]; !ok {
				// Blocks outside the blast are removed by the neighbour updates at the end of the tick, which drop no
				// items of their own.
				return
			}
			if _, seen := visited[neighbour]; seen {
				return
			}
			before := tx.Block(neighbour)
			if _, isAir := before.(Air); isAir {
				return
			}
			if ticker, ok := before.(world.NeighbourUpdateTicker); ok {
				ticker.NeighbourUpdateTick(neighbour, cur, tx)
				if _, isAir := tx.Block(neighbour).(Air); isAir {
					if visited == nil {
						visited = map[cube.Pos]struct{}{pos: {}}
					}
					visited[neighbour] = struct{}{}
					queue = append(queue, neighbour)
				}
			}
		}, tx.Range())
	}
}
