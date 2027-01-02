package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/google/uuid"
)

type endermanType struct{}

var entityEndermanType endermanType
var endermanBox = cube.Box(-.3, 0, -.3, .3, 2.9, .3)
var endermanAttributes = monsterAttributes{40, .3, 7}

type Enderman struct{ *speciesMob }

type endermanState struct {
	monsterState
	neutralAnger
	carried                          world.Block
	targetChangeTime, lastStareSound int
	creepy, staredAt                 bool
}

func NewEnderman(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityEndermanType, entityEndermanType)
}

func (endermanType) EncodeEntity() string        { return "minecraft:enderman" }
func (endermanType) BBox(world.Entity) cube.BBox { return endermanBox }
func (Enderman) SpeciesType() world.EntityType   { return entityEndermanType }
func (m *Enderman) s() *endermanState            { return m.Behaviour().(*endermanState) }

func (t endermanType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	m := &Enderman{&speciesMob{}}
	m.open(tx, h, d, t, m)
	return m
}

func (endermanType) Apply(d *world.EntityData) {
	s := &endermanState{lastStareSound: math.MinInt32}
	s.init(endermanAttributes)
	d.Data = s
}

func (t endermanType) DecodeNBT(n map[string]any, d *world.EntityData) {
	t.Apply(d)
	s := d.Data.(*endermanState)
	s.decodeHostile(d, n)
	j := mobStateWithFallback(n, [2]string{"IsAngry", "Angry"}, [2]string{"carriedBlock", "CarriedBlock"})
	s.creepy = nbtBool(j, "IsAngry") || j["IsAngry"] == nil && nbtBool(j, "Angry")
	s.angerTicks = int(nbtconv.Int32(j, "AngerTime"))
	s.angerTarget, _ = uuid.Parse(golemUUIDString(j["AngryAt"]))
	s.carried = decodeCarriedBlock(j["carriedBlock"], "name", "states")
	if j["carriedBlock"] == nil {
		s.carried = decodeCarriedBlock(j["CarriedBlock"], "Name", "Properties")
	}
}

func (endermanType) EncodeNBT(d *world.EntityData) map[string]any {
	s := d.Data.(*endermanState)
	n := s.encodeHostile(d, endermanAttributes)
	extra := n["adamant:state"].(map[string]any)
	n["IsAngry"] = boolByte(s.creepy)
	extra["AngerTime"] = int32(s.angerTicks)
	// World saves merge compounds into the retained actor. Omission cannot
	// clear an old UUID or block, so overwrite those with a nil UUID or air.
	for _, key := range []string{"Angry", "IsAngry"} {
		if _, ok := extra[key]; ok {
			extra[key] = boolByte(s.creepy)
		}
	}
	if s.angerTarget != uuid.Nil || extra["AngryAt"] != nil || n["AngryAt"] != nil {
		extra["AngryAt"] = golemUUIDNBT(s.angerTarget.String())
	}
	carried := s.carried
	if carried == nil && (n["carriedBlock"] != nil || n["CarriedBlock"] != nil || extra["carriedBlock"] != nil || extra["CarriedBlock"] != nil) {
		carried = block.Air{}
	}
	if carried != nil {
		name, properties := carried.EncodeBlock()
		n["carriedBlock"] = map[string]any{"name": name, "states": properties, "version": chunk.CurrentBlockVersion}
		if extra["carriedBlock"] != nil {
			extra["carriedBlock"] = n["carriedBlock"]
		}
		if extra["CarriedBlock"] != nil {
			extra["CarriedBlock"] = map[string]any{"Name": name, "Properties": properties}
		}
	}
	return n
}

func (Enderman) IsSensitiveToWater() bool { return true }

func (e *Enderman) forgive(id string) {
	s := e.s()
	s.forgiveAnger(&s.ai, id)
}

func (m Enderman) Hurt(d float64, src world.DamageSource) (float64, bool) {
	if m.Dead() || d < 0 {
		return 0, false
	}
	after, ok := m.endermanHurt(src)
	if after != nil {
		defer after()
	}
	if !ok {
		return 0, false
	}
	return m.applyDamage(d, src)
}

func (s *endermanState) Tick(e *Ent, _ *world.Tx) *Movement {
	ai := &s.ai
	ai.MovementSpeed, ai.EyeHeight, ai.FollowRange, ai.StepHeight = s.speed, 2.55, 64, 1
	if s.creepy {
		ai.MovementSpeed += endermanSpeedBonus
	}
	self := monsterSelf(e, entityEndermanType)
	m := ai.Mob(e, self)
	if ai.target != nil || s.angerTicks > 0 || s.angerTarget != uuid.Nil {
		s.updatePersistentAnger(m, true)
	}
	mov := ai.Tick(e, self, s.registerEndermanGoals)
	if !s.dead {
		tickWaterSensitive(m)
	}
	return mov
}
