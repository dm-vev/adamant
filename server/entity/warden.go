package entity

import (
	"math"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// WardenType is the registered Java Warden type.
var entityWardenType wardenType

type wardenType struct{}

func (wardenType) EncodeEntity() string { return "minecraft:warden" }

// BBox ports Warden.getDefaultDimensions: a warden digging or emerging is a
// block tall.
func (wardenType) BBox(e world.Entity) cube.BBox {
	if w, ok := e.(*warden); ok && w.state().diggingOrEmerging() {
		return cube.Box(-.45, 0, -.45, .45, 1, .45)
	}
	return cube.Box(-.45, 0, -.45, .45, 2.9, .45)
}
func (wardenType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		wardenConfig{}.Apply(d)
	}
	return &warden{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (wardenType) DecodeNBT(n map[string]any, d *world.EntityData) {
	var c wardenConfig
	c.health, c.maxHealth = hostileHealth(n, 500)
	src := mobStateWithFallback(n, [2]string{"anger", "Anger"})
	anger, ok := src["anger"].(map[string]any)
	if !ok {
		anger, _ = src["Anger"].(map[string]any)
	}
	suspects, _ := anger["suspects"].([]any)
	for _, raw := range suspects {
		if len(c.anger) >= maxWardenSuspects {
			break
		}
		s, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id, err := uuid.Parse(uuidString(s["uuid"]))
		if err == nil {
			c.anger = append(c.anger, wardenSavedAnger{id, max(0, min(150, int(nbtconv.Int32(s, "anger"))))})
		}
	}
	c.Apply(d)
	d.Data.(*wardenState).speed = nativeBossMovementSpeed(n, wardenBaseMovementSpeed)
}
func (wardenType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*wardenState)
	attrs := []nativeMobAttr{
		hostileHealthAttribute(s.health),
		{Name: "minecraft:movement", Base: wardenBaseMovementSpeed, Current: s.speed, DefaultMin: 0, DefaultMax: 1024, Min: 0, Max: 1024},
		{Name: "minecraft:follow_range", Base: 24, Current: 24, DefaultMin: 0, DefaultMax: 2048, Min: 0, Max: 2048},
		{Name: "minecraft:attack_damage", Base: 30, Current: 30, DefaultMin: 0, DefaultMax: 2048, Min: 0, Max: 2048},
	}
	var suspects []any
	for _, a := range s.anger.saved() {
		suspects = append(suspects, map[string]any{"uuid": uuidIntArray(a.id.String()), "anger": int32(a.anger)})
	}
	extra := mergeNativeMobNBT(readNativeMobExtraState(d.NativeNBT), map[string]any{"anger": map[string]any{"suspects": suspects}})
	delete(extra, "Anger")
	return syncHostileHealth(encodeBossNBT(d, attrs, extra), s.health)
}

type wardenSavedAnger struct {
	id    uuid.UUID
	anger int
}

type wardenConfig struct {
	health, maxHealth float64
	anger             []wardenSavedAnger
}

func (c wardenConfig) Apply(d *world.EntityData) {
	if c.maxHealth <= 0 {
		c.maxHealth = 500
		if c.health <= 0 {
			c.health = c.maxHealth
		}
	}
	s := &wardenState{health: NewHealthManager(c.health, c.maxHealth), effects: NewEffectManager(), speed: wardenBaseMovementSpeed, vibrations: &world.VibrationData{}}
	s.anger = newAngerManagement(c.anger)
	s.br = newWardenBrain(s)
	d.Data = s
}

// wardenPose is the pose of a warden, from the Pose of Java.
type wardenPose uint8

const (
	wardenStanding wardenPose = iota
	wardenEmerging
	wardenDigging
	wardenRoaring
	wardenSniffing
)

type wardenState struct {
	health     *HealthManager
	effects    *EffectManager
	ai         MobAI
	br         *brain
	speed      float64
	dead       bool
	pose       wardenPose
	sonicBoom  bool
	anger      *angerManagement
	vibrations *world.VibrationData
	// clientAnger is Warden.CLIENT_ANGER_LEVEL, the anger viewers see.
	clientAnger int
}

// Warden is the blind guardian of the deep dark, which hunts by sound and
// smell.
type warden struct{ *Ent }

func NewWarden(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityWardenType, wardenConfig{})
}
func (*warden) SpeciesType() world.EntityType { return entityWardenType }
func (w *warden) state() *wardenState         { return w.Behaviour().(*wardenState) }

// ignoresExplosion ports Warden.ignoreExplosion: a warden that digs into the
// ground or emerges from it is not pushed.
func (w *warden) ignoresExplosion() bool { return w.state().diggingOrEmerging() }

// Tick ports Warden.tick: the vibrations a warden hears travel to it.
func (w *warden) Tick(tx *world.Tx, n int64) {
	s := w.state()
	s.effects.Tick(w, tx)
	w.Ent.Tick(tx, n)
	if !s.dead && w.tx != nil {
		tx.World().TickEntityVibrationSystem(tx, w)
	}
}

// FinalizeSpawn ports Warden.finalizeSpawn: a warden may not dig away for a
// minute, and one a shrieker summons emerges from the ground.
func (w *warden) FinalizeSpawn(reason string, _ *vanilla.Random) {
	s := w.state()
	s.br.setWithExpiry(memDigCooldown, true, 1200)
	if reason == "triggered" {
		s.pose = wardenEmerging
		s.br.setWithExpiry(memIsEmerging, true, wardenEmergeTicks)
		w.tx.PlaySound(w.Position(), sound.Event{Name: "agitated", Entity: "minecraft:warden"})
	}
}

func (s *wardenState) mobAI() *MobAI { return &s.ai }
func (s *wardenState) brain() *brain { return s.br }

// customServerAiStep ports Warden.customServerAiStep: a warden darkens the
// sight of players around it every six seconds, and its anger cools down.
func (s *wardenState) customServerAiStep(m *Mob) {
	s.br.tick(m)
	if (m.AI.tickCount+m.AI.entityID)%120 == 0 {
		applyDarknessAround(m.tx, m.data.Pos, 20)
	}
	if m.AI.tickCount%20 == 0 {
		s.anger.tick(m.tx, m.Random(), func(e world.Entity) bool { return wardenCanTarget(m, e) })
		s.syncClientAnger(m)
	}
	s.br.setActiveToFirstValid(activityEmerge, activityDig, activityRoar, activityFight, activityInvestigate, activitySniff, activityIdle)
}

// afterAiStep ports Warden.doPush for the entities the warden touches: it
// grows angry at them and turns to where they are.
func (s *wardenState) afterAiStep(m *Mob) {
	if m.AI.NoAI || s.dead || s.diggingOrEmerging() {
		return
	}
	box := m.BBox()
	for e := range m.tx.EntitiesWithin(box.Grow(.5)) {
		if e.H() == m.H() || spectator(e) || !entityAlive(e) || !e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) {
			continue
		}
		if s.br.has(memTouchCooldown) {
			return
		}
		s.br.setWithExpiry(memTouchCooldown, true, 20)
		s.increaseAngerAt(m, e, 35, true)
		wardenSetDisturbanceLocation(m, s, cube.PosFromVec3(e.Position()))
	}
}

// applyDarknessAround ports Warden.applyDarknessAround: players in survival
// or adventure within the radius are blinded by darkness for thirteen
// seconds unless they already are for longer than ten.
func applyDarknessAround(tx *world.Tx, pos mgl64.Vec3, radius float64) {
	for p := range tx.Players() {
		g, ok := p.(interface{ GameMode() world.GameMode })
		if !ok || (g.GameMode() != world.GameModeSurvival && g.GameMode() != world.GameModeAdventure) {
			continue
		}
		if p.Position().Sub(pos).LenSqr() >= radius*radius {
			continue
		}
		l, ok := p.(interface {
			Living
			Effect(effect.Type) (effect.Effect, bool)
		})
		if !ok {
			continue
		}
		if current, has := l.Effect(effect.Darkness); has && current.Duration() > 199*time.Second/20 {
			continue
		}
		l.AddEffect(effect.New(effect.Darkness, 1, 260*time.Second/20).WithoutParticles())
	}
}

// diggingOrEmerging ports Warden.isDiggingOrEmerging.
func (s *wardenState) diggingOrEmerging() bool {
	return s.pose == wardenDigging || s.pose == wardenEmerging
}

func (s *wardenState) setPose(m *Mob, pose wardenPose) {
	if s.pose != pose {
		s.pose = pose
		m.updateState()
	}
}

// WardenPose reports the poses viewers see the warden in.
func (w *warden) WardenPose() (emerging, digging, roaring, sniffing, sonicBoom bool) {
	s := w.state()
	return s.pose == wardenEmerging, s.pose == wardenDigging, s.pose == wardenRoaring, s.pose == wardenSniffing, s.sonicBoom
}

// ClientAnger returns the warden's synced client anger level (0..150) for Java
// Warden.CLIENT_ANGER_LEVEL metadata.
func (w *warden) ClientAnger() int { return w.state().clientAnger }

// HeartbeatInterval ports Warden.getHeartBeatDelay: the heart of a warden
// beats every two seconds when calm and four times as often when angry.
func (w *warden) HeartbeatInterval() int32 {
	anger := float32(w.state().clientAnger) / 80
	return int32(40 - math.Floor(float64(min(max(anger, 0), 1)*30)))
}

// AngerAt returns how angry the warden is at an entity.
func (w *warden) AngerAt(e world.Entity) int { return w.state().anger.angerOf(e) }

func (w *warden) Health() float64        { return w.state().health.Health() }
func (w *warden) MaxHealth() float64     { return w.state().health.MaxHealth() }
func (w *warden) SetMaxHealth(v float64) { w.state().health.SetMaxHealth(v) }
func (w *warden) Dead() bool             { return w.state().dead || w.Health() <= 0 }

// Hurt ports Warden.isInvulnerableTo and hurtServer: a warden digging or
// emerging takes no damage, and one hurt grows angry at its attacker and
// fights it if it hit directly or from close by.
func (w *warden) Hurt(d float64, src world.DamageSource) (float64, bool) {
	s := w.state()
	if w.Dead() || d < 0 || (src.Fire() && w.FireImmune()) {
		return 0, false
	}
	_, void := src.(VoidDamageSource)
	if s.diggingOrEmerging() && !void {
		return 0, false
	}
	var ok bool
	if d, ok = s.ai.DamageCooldown(w.tx, d); !ok {
		return 0, false
	}
	if d, ok = mobEffectDamage(s.effects, d, src); !ok {
		return 0, false
	}
	s.health.AddHealth(-d)
	s.ai.Hurt(src)
	w.viewAction(HurtAction{})
	onMobHurt(w.tx, w)
	if w.Dead() {
		s.dead = true
		w.viewAction(DeathAction{})
		dropAllDeathLoot(w.tx, w, src)
		_ = w.CloseIn(w.tx)
		return d, true
	}
	if !s.ai.NoAI && s.ai.started {
		m := s.ai.Mob(w.Ent, w)
		attacker := mobKiller(src)
		s.increaseAngerAt(m, attacker, 80+20, false)
		if !s.br.has(memAttackTarget) && attacker != nil {
			if _, living := attacker.(Living); living {
				_, indirect := src.(ProjectileDamageSource)
				if !indirect || attacker.Position().Sub(w.Position()).LenSqr() < 25 {
					s.setAttackTarget(attacker)
				}
			}
		}
	}
	return d, true
}
func (w *warden) Heal(v float64, _ world.HealingSource) float64 {
	if v <= 0 || w.Dead() {
		return 0
	}
	a := w.Health()
	w.state().health.AddHealth(v)
	return w.Health() - a
}

// KnockBack does nothing: a warden resists all knockback.
func (w *warden) KnockBack(mgl64.Vec3, float64, float64) {}
func (w *warden) AddEffect(e effect.Effect) {
	if e.Type() != effect.Poison && e.Type() != effect.FatalPoison {
		w.state().effects.Add(e, w)
	}
}
func (w *warden) RemoveEffect(t effect.Type) { w.state().effects.Remove(t, w) }
func (w *warden) Effects() []effect.Effect   { return w.state().effects.Effects() }
func (w *warden) Speed() float64             { return w.state().speed }
func (w *warden) SetSpeed(v float64)         { w.state().speed = max(0, min(1024, v)) }
func (w *warden) viewAction(a world.EntityAction) {
	world.BroadcastEntityAction(w.tx, w, a)
}

func (b *wardenState) effectManager() *EffectManager { return b.effects }
