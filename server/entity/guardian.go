package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

var (
	entityGuardianType      guardianType
	entityElderGuardianType elderGuardianType
)

type guardianType struct{}
type elderGuardianType struct{}

type guardianConfig struct{ elder bool }

func (c guardianConfig) Apply(d *world.EntityData) { d.Data = newGuardianBehaviour(nil, c.elder) }

func NewGuardian(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityGuardianType, guardianConfig{})
}

func NewElderGuardian(o world.EntitySpawnOpts) *world.EntityHandle {
	return o.New(entityElderGuardianType, guardianConfig{elder: true})
}

func (guardianType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		guardianConfig{}.Apply(d)
	}
	return d.Data.(*guardianBehaviour).entity(&Ent{tx: tx, handle: h, data: d})
}

func (elderGuardianType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	if d.Data == nil {
		guardianConfig{elder: true}.Apply(d)
	}
	return d.Data.(*guardianBehaviour).entity(&Ent{tx: tx, handle: h, data: d})
}

func (guardianType) EncodeEntity() string { return "minecraft:guardian" }

func (elderGuardianType) EncodeEntity() string { return "minecraft:elder_guardian" }

func (guardianType) BBox(e world.Entity) cube.BBox {
	return mobBBox(.85, .85)
}

func (elderGuardianType) BBox(e world.Entity) cube.BBox {
	return mobBBox(1.9975, 1.9975)
}

func (guardianType) DecodeNBT(m map[string]any, d *world.EntityData) {
	d.Data = newGuardianBehaviour(m, false)
}

func (elderGuardianType) DecodeNBT(m map[string]any, d *world.EntityData) {
	d.Data = newGuardianBehaviour(m, true)
}

func (guardianType) EncodeNBT(d *world.EntityData) map[string]any {
	return d.Data.(*guardianBehaviour).encodeNBT(d, map[string]any{})
}

func (elderGuardianType) EncodeNBT(d *world.EntityData) map[string]any {
	return entityGuardianType.EncodeNBT(d)
}

type guardian struct{ guardianMob }
type elderGuardian struct{ guardianMob }
type guardianMob struct{ *oceanMob }

func (m *guardianMob) b() *guardianBehaviour { return m.Behaviour().(*guardianBehaviour) }

type guardianBehaviour struct {
	oceanBase
	beamTarget    *world.EntityHandle
	stroll        *randomStrollGoal
	elder, moving bool
}

func newGuardianBehaviour(m map[string]any, elder bool) *guardianBehaviour {
	b := &guardianBehaviour{elder: elder}
	if elder {
		b.init(m, 80, .3, 16)
	} else {
		b.init(m, 30, .5, 16)
	}
	return b
}

func (b *guardianBehaviour) entity(e *Ent) world.Entity {
	m := guardianMob{&oceanMob{e, &b.oceanBase}}
	if b.elder {
		return &elderGuardian{m}
	}
	return &guardian{m}
}

func (m *guardianMob) BeamTarget() world.Entity {
	h := m.b().beamTarget
	if h == nil {
		return nil
	}
	target, ok := h.Entity(m.tx)
	if !ok {
		return nil
	}
	return target
}

var _ world.EntityType = guardianType{}
var _ world.EntityType = elderGuardianType{}
var _ Living = (*guardian)(nil)
var _ Living = (*elderGuardian)(nil)
