package entity

import (
	"math"
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// DragonPhase is the Java EnderDragon phase ID.
type dragonPhase int32

const (
	dragonHoldingPattern dragonPhase = iota
	dragonStrafePlayer
	dragonLandingApproach
	dragonLanding
	dragonTakeoff
	dragonSittingFlaming
	dragonSittingScanning
	dragonSittingAttacking
	dragonChargingPlayer
	dragonDying
	dragonHovering
)

// dragonEyeHeight is the eye height of the 16 by 8 ender dragon.
const dragonEyeHeight = 8 * .85

// The indices of the dragon's parts, in the order of EnderDragon.subEntities.
const (
	dragonPartHead = iota
	dragonPartNeck
	dragonPartBody
	dragonPartTail1
	dragonPartTail2
	dragonPartTail3
	dragonPartWing1
	dragonPartWing2
)

// dragonParts are the names, widths and heights of the EnderDragonParts.
var dragonParts = [8]struct {
	name          string
	width, height float64
}{
	{"head", 1, 1}, {"neck", 3, 3}, {"body", 5, 3},
	{"tail1", 2, 2}, {"tail2", 2, 2}, {"tail3", 2, 2},
	{"wing1", 4, 3}, {"wing2", 4, 3},
}

// EnderDragonBehaviourConfig configures an EnderDragon's persistent runtime state.
type enderDragonBehaviourConfig struct {
	Health        float64
	MaxHealth     float64
	Phase         dragonPhase
	FightOrigin   cube.Pos
	DeathTime     int
	SittingDamage float64
	Fight         world.DragonFight
	healthSet     bool
}

// NewEnderDragon creates an EnderDragon. The fight controller is attached by the world lifecycle.
func NewEnderDragon(opts world.EntitySpawnOpts) *world.EntityHandle {
	return opts.New(entityEnderDragonType, enderDragonBehaviourConfig{Phase: dragonHovering})
}

var entityEnderDragonType enderDragonType

type enderDragonType struct{}

func (enderDragonType) EncodeEntity() string { return "minecraft:ender_dragon" }
func (enderDragonType) Open(tx *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	if data.Data == nil {
		enderDragonBehaviourConfig{Phase: dragonHovering}.Apply(data)
	}
	dragon := &enderDragon{Ent: &Ent{tx: tx, handle: h, data: data}}
	if fight := tx.DragonFight(); fight != nil {
		fight.AttachDragon(dragon)
	}
	return dragon
}
func (enderDragonType) BBox(world.Entity) cube.BBox { return cube.Box(-2.5, 0, -1.5, 2.5, 3, 1.5) }
func (enderDragonType) DecodeNBT(m map[string]any, data *world.EntityData) {
	state, health, maximum, set := nativeMobStateAndHealth(m)
	c := enderDragonBehaviourConfig{
		Health: health, MaxHealth: maximum, healthSet: set,
		Phase: dragonHovering, FightOrigin: nbtconv.Pos(state, "FightOrigin"),
		DeathTime: int(nbtconv.Int32(state, "DragonDeathTime")),
	}
	if phase, ok := state["DragonPhase"].(int32); ok {
		c.Phase = dragonPhase(phase)
	}
	if sd := float64(nbtconv.Float32(state, "sitting_damage_received")); isFiniteFloat(sd) {
		c.SittingDamage = sd
	}
	c.Apply(data)
}

func (enderDragonType) EncodeNBT(data *world.EntityData) map[string]any {
	b := data.Data.(*enderDragonBehaviour)
	health, maximum := float32(b.health.Health()), float32(b.health.MaxHealth())
	tags := map[string]any{
		"Health": health, "MaxHealth": maximum, "DragonPhase": int32(b.phase),
		"DragonDeathTime": int32(b.deathTime), "sitting_damage_received": b.sittingDamage,
		"FightOrigin": nbtconv.PosToInt32Slice(b.origin),
	}
	// Refresh retained overrides without replacing unrelated world metadata.
	extra := readNativeMobExtraState(data.NativeNBT)
	for key := range extra {
		if value, ok := tags[key]; ok {
			extra[key] = value
		} else {
			delete(extra, key)
		}
	}
	if len(extra) != 0 {
		tags["adamant:state"] = extra
	}
	if _, ok := nativeMobAttribute(data.NativeNBT, "minecraft:health"); ok {
		tags["Attributes"] = []any{map[string]any{
			"Name": "minecraft:health", "Base": maximum, "Current": health, "Max": maximum, "DefaultMax": maximum,
		}}
	}
	return tags
}

func (c enderDragonBehaviourConfig) Apply(data *world.EntityData) { data.Data = c.New() }
func (c enderDragonBehaviourConfig) New() *enderDragonBehaviour {
	maximum := c.MaxHealth
	if maximum <= 0 || !isFiniteFloat(maximum) {
		maximum = 200
	}
	health := c.Health
	if !c.healthSet && health <= 0 {
		health = maximum
	}
	phase := c.Phase
	if phase < dragonHoldingPattern || phase > dragonHovering {
		phase = dragonHovering
	}
	b := &enderDragonBehaviour{
		health: NewHealthManager(health, maximum), movement: &MovementComputer{NoBlockCollisions: true},
		origin: c.FightOrigin, deathTime: c.DeathTime, sittingDamage: float32(c.SittingDamage),
		fight: c.Fight, flightHead: -1, growlTime: 100,
	}
	// readAdditionalSaveData sets the phase through the manager, so that it
	// begins.
	b.setPhase(nil, nil, phase)
	return b
}

type enderDragonBehaviour struct {
	health        *HealthManager
	movement      *MovementComputer
	phase         dragonPhase
	phaseSet      bool
	ph            dragonPhases
	tickCount     int64
	origin        cube.Pos
	deathTime     int
	sittingDamage float32
	fight         world.DragonFight

	nearestCrystal *world.EntityHandle
	flight         [64]dragonFlightSample
	flightHead     int
	yRotA          float32
	inWall         bool

	// parts are the positions of the parts, the bottom centres of their
	// boxes, as EnderDragonPart positions.
	parts    [8]mgl64.Vec3
	partsSet bool

	hurtTime         int
	invulnerableTime int
	lastHurt         float32
	wingHitTicks     map[*world.EntityHandle]int64
	dead             bool

	flapTime  float64
	oFlapTime float64
	growlTime int

	nodes            [24]cube.Pos
	nodesInitialized bool
}

// EnderDragon runs the server-side dragon phase machine and flight behavior.
type enderDragon struct{ *Ent }

func (d *enderDragon) behaviour() *enderDragonBehaviour { return d.Behaviour().(*enderDragonBehaviour) }

// DragonPartBox describes one independently hittable Java dragon body part.
type dragonPartBox struct {
	Name string
	Box  cube.BBox
}

// PartBoxes returns the boxes of the dragon's head, neck, body, three tail
// segments and two wings, where its last tick put them.
func (d *enderDragon) PartBoxes() [8]dragonPartBox {
	b := d.behaviour()
	if !b.partsSet {
		b.placeParts(d, false)
	}
	var boxes [8]dragonPartBox
	for i := range boxes {
		boxes[i] = dragonPartBox{Name: dragonParts[i].name, Box: b.partBox(i)}
	}
	return boxes
}

// partBox returns the box of a part, as Entity.getBoundingBox of the part.
func (b *enderDragonBehaviour) partBox(i int) cube.BBox {
	p, w, h := b.parts[i], dragonParts[i].width/2, dragonParts[i].height
	return cube.Box(p[0]-w, p[1], p[2]-w, p[0]+w, p[1]+h, p[2]+w)
}

// PartAt resolves a point against the dragon's body parts, preferring head/neck.
func (d *enderDragon) PartAt(pos mgl64.Vec3) (string, bool) {
	for _, part := range d.PartBoxes() {
		min, max := part.Box.Min(), part.Box.Max()
		if pos[0] >= min[0] && pos[0] <= max[0] && pos[1] >= min[1] && pos[1] <= max[1] && pos[2] >= min[2] && pos[2] <= max[2] {
			return part.Name, true
		}
	}
	return "", false
}

// PartHitFrom returns the nearest part intersected by a finite ray.
func (d *enderDragon) PartHitFrom(start, direction mgl64.Vec3, distance float64) (string, mgl64.Vec3, bool) {
	if direction.Len() == 0 || distance < 0 {
		return "", mgl64.Vec3{}, false
	}
	direction = direction.Normalize()
	nearest := distance
	name := ""
	for _, part := range d.PartBoxes() {
		if hitDistance, ok := dragonRayBox(part.Box, start, direction, nearest); ok {
			nearest, name = hitDistance, part.Name
		}
	}
	if name == "" {
		return "", mgl64.Vec3{}, false
	}
	return name, start.Add(direction.Mul(nearest)), true
}

func dragonRayBox(box cube.BBox, start, direction mgl64.Vec3, maxDistance float64) (float64, bool) {
	minimum, maximum := box.Min(), box.Max()
	near, far := 0.0, maxDistance
	for axis := range 3 {
		if math.Abs(direction[axis]) < 1e-9 {
			if start[axis] < minimum[axis] || start[axis] > maximum[axis] {
				return 0, false
			}
			continue
		}
		first := (minimum[axis] - start[axis]) / direction[axis]
		second := (maximum[axis] - start[axis]) / direction[axis]
		if first > second {
			first, second = second, first
		}
		near = max(near, first)
		far = min(far, second)
		if near > far {
			return 0, false
		}
	}
	return near, far >= 0 && near <= maxDistance
}

// Tick ports the ticks of the EnderDragon: tickDeath while it dies, and
// otherwise its aiStep, which runs its phase, flies it at the target of the
// phase and moves its parts.
func (b *enderDragonBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	if b.dead {
		return nil
	}
	b.tickCount++
	if b.hurtTime > 0 {
		b.hurtTime--
	}
	if b.invulnerableTime > 0 {
		b.invulnerableTime--
	}
	if b.health.Health() <= 0 {
		return b.tickDeath(e, tx)
	}
	startRot := e.data.Rot
	b.checkCrystals(e, tx)
	e.data.Rot[0] = float64(wrapDegrees32(float32(e.data.Rot[0])))
	b.recordFlight(e)
	phase := b.phase
	b.tickPhase(e, tx)
	if b.phase != phase {
		b.tickPhase(e, tx)
	}
	m := b.fly(e, tx, startRot)
	// Use the handle's transaction-bound dragon for both damage and fight
	// callbacks. A detached behaviour may have no matching open entity.
	dragon, ok := e.living().(*enderDragon)
	if !ok || dragon.Ent != e {
		dragon = &enderDragon{Ent: e}
	}
	b.placeParts(dragon, true)
	b.updateAmbientSounds(e, tx)
	if b.fight != nil {
		b.fight.UpdateDragon(tx, dragon)
	}
	return m
}

// updateAmbientSounds ports the wing-flap and ambient-growl timers of
// EnderDragon::postAiStep (bds/26.51.1 0x5993E11..0x5993F46).
func (b *enderDragonBehaviour) updateAmbientSounds(e *Ent, tx *world.Tx) {
	b.oFlapTime = b.flapTime
	if dragonSitting(b.phase) {
		b.flapTime += 0.1
	} else {
		vel := e.data.Vel
		horizVel := math.Hypot(vel[0], vel[2])
		flapSpeed := (0.2 / (horizVel*10 + 1)) * math.Pow(2, vel[1])
		if b.inWall {
			flapSpeed *= 0.5
		}
		b.flapTime += flapSpeed
	}
	r := tx.RegionRandom()
	if math.Cos(b.oFlapTime*2*math.Pi) <= -0.3 && math.Cos(b.flapTime*2*math.Pi) >= -0.3 {
		tx.PlaySound(e.Position(), sound.Custom{Name: "entity.ender_dragon.flap", Volume: 5, Pitch: float64(0.8 + r.NextFloat()*0.3)})
	}
	if !dragonSitting(b.phase) {
		b.growlTime--
		if b.growlTime <= 0 {
			tx.PlaySound(e.Position(), sound.Custom{Name: "entity.ender_dragon.growl", Volume: 2.5, Pitch: float64(0.8 + r.NextFloat()*0.3)})
			b.growlTime = 200 + int(r.NextInt(200))
		}
	}
}

// tickDeath ports EnderDragon.tickDeath: the dragon rises for ten seconds,
// dropping experience in its last fifty ticks, and then ends the fight.
func (b *enderDragonBehaviour) tickDeath(e *Ent, tx *world.Tx) *Movement {
	dragon := &enderDragon{Ent: e}
	if b.fight != nil {
		b.fight.UpdateDragon(tx, dragon)
	}
	b.deathTime++
	if b.deathTime >= 180 && b.deathTime <= 200 {
		offset := mgl64.Vec3{float64((rand.Float32() - .5) * 8), 2 + float64((rand.Float32()-.5)*4), float64((rand.Float32() - .5) * 8)}
		tx.AddParticle(e.Position().Add(offset), particle.HugeExplosion{})
	}
	xp := 500
	if b.fight != nil && !b.fight.HasPreviouslyKilledDragon() {
		xp = 12000
	}
	drops := tx.World().GameRuleBool("mob_drops")
	if b.deathTime > 150 && b.deathTime%5 == 0 && drops {
		for _, orb := range NewExperienceOrbs(tx, e.Position(), int(math.Floor(float64(float32(xp)*.08)))) {
			tx.AddEntity(orb)
		}
	}
	if b.deathTime == 1 {
		world.BroadcastEntityState(tx, dragon)
		dragon.viewAction(DragonDeathAction{})
	}
	if b.deathTime == 2 {
		tx.PlayGlobalSound(e.Position(), sound.Custom{Name: "entity.ender_dragon.death", Volume: 10, Pitch: 1})
	}
	m := b.movement.TickMovement(e, e.Position(), mgl64.Vec3{0, float64(float32(.1)), 0}, e.Rotation(), e.Rotation(), tx)
	e.data.Pos, e.data.Rot = m.Position(), m.Rotation()
	m.vel, m.dvel = e.data.Vel, mgl64.Vec3{}
	for i := range b.parts {
		b.parts[i][1] += float64(float32(.1))
	}
	if b.deathTime >= 200 {
		if drops {
			for _, orb := range NewExperienceOrbs(tx, e.Position(), int(math.Floor(float64(float32(xp)*.2)))) {
				tx.AddEntity(orb)
			}
		}
		if b.fight != nil {
			b.fight.SetDragonKilled(tx, dragon)
		}
		b.dead = true
		_ = e.CloseIn(tx)
		m.releaseViewers()
		return nil
	}
	return m
}

func (d *enderDragon) Health() float64        { return d.behaviour().health.Health() }
func (d *enderDragon) MaxHealth() float64     { return d.behaviour().health.MaxHealth() }
func (d *enderDragon) SetMaxHealth(h float64) { d.behaviour().health.SetMaxHealth(h) }
func (d *enderDragon) Dead() bool             { b := d.behaviour(); return b.dead || b.health.Health() <= 0 }

func (d *enderDragon) Heal(amount float64, _ world.HealingSource) float64 {
	if d.Dead() || amount <= 0 {
		return 0
	}
	old := d.Health()
	d.behaviour().health.AddHealth(amount)
	return d.Health() - old
}

// KnockBack ports EnderDragon.knockback: a flying dragon is knocked back as
// any living entity in the air, and a sitting one not at all.
func (d *enderDragon) KnockBack(src mgl64.Vec3, force, height float64) {
	if !dragonSitting(d.behaviour().phase) {
		knockBack(d, src, force, height)
	}
}

func (d *enderDragon) AddEffect(e effect.Effect) {}
func (d *enderDragon) RemoveEffect(effect.Type)  {}
func (d *enderDragon) Effects() []effect.Effect  { return nil }
func (d *enderDragon) Speed() float64            { return 0.6 }
func (d *enderDragon) SetSpeed(float64)          {}
func (d *enderDragon) EyeHeight() float64        { return dragonEyeHeight }

// CanUsePortal reports false: the dragon uses no portal or gateway, as
// EnderDragon.canUsePortal.
func (d *enderDragon) CanUsePortal() bool { return false }

func (d *enderDragon) Phase() dragonPhase                     { return d.behaviour().phase }
func (d *enderDragon) DragonPhaseID() int32                   { return int32(d.behaviour().phase) }
func (d *enderDragon) SetPhase(p dragonPhase)                 { d.behaviour().setPhase(d.tx, d.Ent, p) }
func (d *enderDragon) SetDragonFight(fight world.DragonFight) { d.behaviour().fight = fight }
func (d *enderDragon) SetFightOrigin(origin cube.Pos)         { d.behaviour().origin = origin }
func (d *enderDragon) FightOrigin() cube.Pos                  { return d.behaviour().origin }
func (d *enderDragon) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(d.tx, d, a)
}

var _ world.EntityType = enderDragonType{}
var _ Living = (*enderDragon)(nil)

// dragonLineOfSight reports if no block intersects the line between two
// points.
func dragonLineOfSight(tx *world.Tx, start, end mgl64.Vec3) bool {
	blocked := false
	trace.TraverseBlocks(start, end, func(pos cube.Pos) bool {
		bl, loaded := tx.BlockLoaded(pos)
		if !loaded {
			blocked = true
			return false
		}
		if trace.BlockIntersects(pos, tx, bl, start, end) {
			blocked = true
			return false
		}
		return true
	})
	return !blocked
}
