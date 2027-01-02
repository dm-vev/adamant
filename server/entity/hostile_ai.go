package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func (b *hostileBase) mobAI() *MobAI { return &b.ai }

// hostileSelf returns the entity of a hostile mob for the species of kind.
func hostileSelf(e *Ent, kind string) world.Entity {
	if w := e.living(); w != e {
		return w
	}
	return hostileTypeFor(kind).wrap(e)
}

func (b *hostileBase) prepareAI(eyeHeight, followRange float64) {
	ai := &b.ai
	ai.MovementSpeed, ai.EyeHeight, ai.FollowRange = b.speed, eyeHeight, followRange
	if a, ok := b.attrs["minecraft:follow_range"]; ok {
		// The follow range of the kind, raised by the bonus it spawned with.
		a.Base = ai.FollowRange
		ai.FollowRange = a.value(0, 2048)
	}
}

// walkTargetValue ports Monster.getWalkTargetValue.
func (b *hostileBase) walkTargetValue(m *Mob, pos cube.Pos) float64 {
	return monsterWalkTarget(m, pos)
}

func (b *hostileBase) meleeHit(m *Mob, l Living, knockback float64) (float64, bool) {
	damage := b.attack
	if w, ok := b.main.Item().(item.Weapon); ok {
		// The attack damage of a weapon counts the point a bare hand deals,
		// which the attribute of a mob replaces.
		damage += w.AttackDamage() - 1
	}
	dealt, hurt := l.Hurt(damage, AttackDamageSource{Attacker: m.Self})

	if hurt {
		l.KnockBack(m.data.Pos, knockback, .4)
	}
	return dealt, hurt
}

func (b *hostileBase) attackDamageBase() float64 { return b.attack }

// The husk and parched riders of a camel husk broadcast their links
// after both riders and the vehicle have been added to the world.
type undeadState struct {
	hostileBase
	ridingLinkPending bool
}

func (b *undeadState) tickRidingLink(m *Ent, tx *world.Tx) {
	if !b.ridingLinkPending || m.Riding() == nil {
		return
	}
	if vehicle, ok := m.Riding().Entity(tx); ok {
		if camel, ok := vehicle.(*CamelHusk); ok {
			camel.broadcastLink(tx, m.H(), true)
			b.ridingLinkPending = false
		}
	}
}

// burnUndead ports Mob.burnUndead: in a sun burn tick a helmet takes the heat
// and wears down, otherwise the mob catches fire for eight seconds.
func (b *undeadState) burnUndead(e *Ent, tx *world.Tx) {
	if !sunBurnTick(e, tx) {
		return
	}
	if b.head.Empty() {
		if e.OnFireDuration() < 8*time.Second {
			e.SetOnFire(8 * time.Second)
		}
		return
	}
	if _, durable := b.head.Item().(item.Durable); durable {
		b.head = b.head.Damage(randInt(entRandom(tx, e), 2))
		if b.head.Empty() {
			viewEquipment(tx, e.living())
		}
	}
}

// sunBurnTick ports Mob.isSunBurnTick: in daylight a mob that sees the sky and
// is not in water, rain or powder snow burns with a chance growing with the
// brightness at its eyes.
func sunBurnTick(e *Ent, tx *world.Tx) bool {
	if tx.World().Dimension() != world.Overworld || tx.IsDarkOutside() {
		return false
	}
	pos := e.Position()
	eye := cube.PosFromVec3(mgl64.Vec3{pos[0], entityEyeY(e.living()), pos[2]})
	brightness := float32(tx.RawBrightness(eye)) / 15
	brightness /= 4 - 3*brightness
	if brightness <= 0.5 || entRandom(tx, e).NextFloat()*30 >= (brightness-0.4)*2 {
		return false
	}
	if e.inRain(tx) || sunBurnInWater(tx, e) || e.data.InPowderSnow || e.data.WasInPowderSnow {
		return false
	}
	return tx.SkyLight(eye) >= 15
}

func sunBurnInWater(tx *world.Tx, e *Ent) bool {
	box := e.H().Type().BBox(e.living()).Translate(e.Position()).Grow(-0.001)
	minP, maxP := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())
	for x := minP[0]; x <= maxP[0]; x++ {
		for y := minP[1]; y <= maxP[1]; y++ {
			for z := minP[2]; z <= maxP[2]; z++ {
				if liquid, ok := tx.Liquid(cube.Pos{x, y, z}); ok && liquid.LiquidType() == "water" {
					return true
				}
			}
		}
	}
	return false
}

// BreakDoorGoal makes a mob break the wooden door in its way, ported from
// Java's BreakDoorGoal and DoorInteractGoal.
type breakDoorGoal struct {
	goalFlags
	validDifficulty func(world.Difficulty) bool

	door              doorInteract
	breakTime         int
	lastBreakProgress int
}

// doorInteract ports DoorInteractGoal: the door a mob walks into and
// whether it passed it.
type doorInteract struct {
	pos             cube.Pos
	hasDoor, passed bool
	dirX, dirZ      float64
}

// NewBreakDoorGoal returns a BreakDoorGoal for the difficulties valid
// returns true for.
func newBreakDoorGoal(valid func(world.Difficulty) bool) *breakDoorGoal {
	return &breakDoorGoal{validDifficulty: valid, lastBreakProgress: -1}
}

const doorBreakTime = 240

// woodenDoor reports if a position holds a door a mob opens by hand.
func woodenDoor(tx *world.Tx, pos cube.Pos) bool {
	switch tx.Block(pos).(type) {
	case block.WoodDoor, block.CopperDoor:
		return true
	}
	return false
}

func doorOpen(tx *world.Tx, pos cube.Pos) (open, ok bool) {
	switch d := tx.Block(pos).(type) {
	case block.WoodDoor:
		return d.Open, true
	case block.CopperDoor:
		return d.Open, true
	}
	return false, false
}

// setDoorOpen ports DoorBlock.setOpen: it opens or closes the wooden door
// at a position, with its sound.
func setDoorOpen(tx *world.Tx, pos cube.Pos, open bool) {
	if current, ok := doorOpen(tx, pos); !ok || current == open {
		return
	}
	switch d := tx.Block(pos).(type) {
	case block.WoodDoor:
		d.Activate(pos, cube.FaceUp, tx, nil, &item.UseContext{})
	case block.CopperDoor:
		d.Activate(pos, cube.FaceUp, tx, nil, &item.UseContext{})
	}
	event := world.GameEventBlockClose
	if open {
		event = world.GameEventBlockOpen
	}
	tx.EmitGameEvent(event, pos.Vec3Centre(), world.GameEventContext{})
}

// open ports DoorInteractGoal.isOpen.
func (d *doorInteract) open(m *Mob) bool {
	if !d.hasDoor {
		return false
	}
	open, ok := doorOpen(m.tx, d.pos)
	if !ok {
		d.hasDoor = false
		return false
	}
	return open
}

// find ports DoorInteractGoal.canUse: the wooden door in the next nodes of
// the path of a mob that ran into something, or right above its feet.
func (d *doorInteract) find(m *Mob) bool {
	if !m.AI.collidedHorizontally {
		return false
	}
	path := m.AI.nav.Path()
	if path == nil || path.Done() {
		return false
	}
	for i := 0; i < min(path.next+2, path.NodeCount()); i++ {
		n := path.nodes[i]
		d.pos = cube.Pos{n.x, n.y + 1, n.z}
		dx, dz := float64(d.pos.X())-m.data.Pos[0], float64(d.pos.Z())-m.data.Pos[2]
		if dx*dx+dz*dz > 2.25 {
			continue
		}
		if d.hasDoor = woodenDoor(m.tx, d.pos); d.hasDoor {
			return true
		}
	}
	d.pos = m.BlockPos().Side(cube.FaceUp)
	d.hasDoor = woodenDoor(m.tx, d.pos)
	return d.hasDoor
}

// start ports DoorInteractGoal.start.
func (d *doorInteract) start(m *Mob) {
	d.passed = false
	d.dirX = float64(d.pos.X()) + .5 - m.data.Pos[0]
	d.dirZ = float64(d.pos.Z()) + .5 - m.data.Pos[2]
}

// tick ports DoorInteractGoal.tick: the mob passed the door once it is on
// its other side.
func (d *doorInteract) tick(m *Mob) {
	dx, dz := float64(d.pos.X())+.5-m.data.Pos[0], float64(d.pos.Z())+.5-m.data.Pos[2]
	if d.dirX*dx+d.dirZ*dz < 0 {
		d.passed = true
	}
}

func (g *breakDoorGoal) CanUse(m *Mob) bool {
	if !g.door.find(m) || mobGriefingDisabled(m.tx) {
		return false
	}
	return g.validDifficulty(m.tx.World().Difficulty()) && !g.door.open(m)
}

func (g *breakDoorGoal) CanContinueToUse(m *Mob) bool {
	return !g.door.passed && g.breakTime <= doorBreakTime && !g.door.open(m) &&
		g.door.pos.Vec3Centre().Sub(m.data.Pos).LenSqr() < 4 && g.validDifficulty(m.tx.World().Difficulty())
}

func (g *breakDoorGoal) Start(m *Mob) {
	g.door.start(m)
	g.breakTime = 0
	viewers := m.tx.Viewers(g.door.pos.Vec3Centre())
	for _, v := range viewers {
		v.ViewBlockAction(g.door.pos, block.StartCrackAction{BreakTime: doorBreakTime * time.Second / 20})
	}
	m.tx.ReleaseViewers(viewers)
}

func (g *breakDoorGoal) Stop(m *Mob) {
	viewers := m.tx.Viewers(g.door.pos.Vec3Centre())
	for _, v := range viewers {
		v.ViewBlockAction(g.door.pos, block.StopCrackAction{})
	}
	m.tx.ReleaseViewers(viewers)
	g.lastBreakProgress = -1
}

func (g *breakDoorGoal) RequiresUpdateEveryTick() bool { return true }

func (g *breakDoorGoal) Tick(m *Mob) {
	g.door.tick(m)
	if m.Random().NextInt(20) == 0 {
		m.tx.PlaySound(g.door.pos.Vec3Centre(), sound.Custom{Name: "entity.zombie.attack_wooden_door", Volume: 1, Pitch: 1})
		m.swing()
	}
	g.breakTime++
	if g.breakTime == doorBreakTime && g.validDifficulty(m.tx.World().Difficulty()) {
		door := m.tx.Block(g.door.pos)
		lower := g.door.pos
		switch d := door.(type) {
		case block.WoodDoor:
			if d.Top {
				lower = g.door.pos.Side(cube.FaceDown)
			}
		case block.CopperDoor:
			if d.Top {
				lower = g.door.pos.Side(cube.FaceDown)
			}
		}
		m.tx.SetBlock(lower, nil, nil)
		m.tx.SetBlock(lower.Side(cube.FaceUp), nil, nil)
		m.tx.PlaySound(g.door.pos.Vec3Centre(), sound.Custom{Name: "entity.zombie.break_wooden_door", Volume: 1, Pitch: 1})
		m.tx.AddParticle(g.door.pos.Vec3Centre(), particle.BlockBreak{Block: door})
	}
}

// attackDamageBase returns the attack damage attribute of the mob, without
// its weapon.
