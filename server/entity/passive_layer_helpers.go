package entity

import (
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// anyBlockPosition checks the block positions covered by a box, including
// the blocks containing its minimum and maximum corners.
func anyBlockPosition(box cube.BBox, match func(cube.Pos) bool) bool {
	lo, hi := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				if match(cube.Pos{x, y, z}) {
					return true
				}
			}
		}
	}
	return false
}

// shearOff ports Mob.shearItem: the item drops at the seat of the mob, which
// plays its shearing sound and emits a shear game event.
func shearOff(tx *world.Tx, e world.Entity, user world.Entity, stack item.Stack, seatHeight float64, soundType string) {
	pos := e.Position().Add(mgl64.Vec3{0, seatHeight, 0})
	tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos}, stack))
	tx.PlaySound(e.Position(), sound.Event{Name: soundType, Entity: e.H().Type().EncodeEntity()})
	tx.EmitGameEvent(world.GameEventShear, e.Position(), world.GameEventContext{Source: user})
}

// sheepColourForClimate draws the fleece colour for natural and template
// spawns. Only a common roll consumes the second draw for pink.
func sheepColourForClimate(random *vanilla.Random, climate string) int {
	var rare [4]int
	common := 0
	switch climate {
	case "warm":
		rare, common = [4]int{7, 8, 0, 15}, 12
	case "cold":
		rare, common = [4]int{8, 7, 0, 12}, 15
	default:
		rare = [4]int{15, 7, 8, 12}
	}
	choice := random.NextInt(100)
	for i, weight := range [...]int32{5, 5, 5, 3} {
		choice -= weight
		if choice < 0 {
			return rare[i]
		}
	}
	if random.NextInt(500) == 499 {
		return 6
	}
	return common
}

// dropShorn spawns what an entity sheds when it is sheared at the position
// given, as spawnAtLocation does: one item to an entity.
func dropShorn(tx *world.Tx, at mgl64.Vec3, shorn item.Stack) {
	for range shorn.Count() {
		tx.AddEntity(NewItemDrop(tx, world.EntitySpawnOpts{Position: at}, shorn.Grow(1-shorn.Count())))
	}
}

// playSaddleEquip plays the sound a mob makes when it is saddled, as
// LivingEntity.onEquipItem does with the getEquipSound of the mob: Pig and
// Strider override the horse saddle sound of the Equippable of a saddle with
// their own.
func playSaddleEquip(tx *world.Tx, e world.Entity, name string) {
	tx.PlaySound(e.Position(), sound.Custom{Name: name, Volume: 1, Pitch: 1})
}

// shootVelocity ports Projectile.getMovementToShoot: the direction, spread
// by a triangular distribution growing with the uncertainty, at the power
// passed.
func shootVelocity(r *vanilla.Random, d mgl64.Vec3, power, uncertainty float64) mgl64.Vec3 {
	spread := .0172275 * uncertainty
	triangle := func() float64 { return spread * (r.NextDouble() - r.NextDouble()) }
	return d.Normalize().Add(mgl64.Vec3{triangle(), triangle(), triangle()}).Mul(power)
}

// tickWaterSensitive ports the damage water deals in LivingEntity.aiStep to
// mobs sensitive to water while they stand in water or rain.
func tickWaterSensitive(m *Mob) {
	top := mgl64.Vec3{m.data.Pos[0], m.BBox().Max()[1], m.data.Pos[2]}
	if m.InWater() || m.tx.RainingAt(m.BlockPos()) || m.tx.RainingAt(cube.PosFromVec3(top)) {
		if l, ok := m.Self.(Living); ok {
			l.Hurt(1, DrowningDamageSource{})
		}
	}
}

// nearbyAlivePlayer ports Level.hasNearbyAlivePlayer.
func nearbyAlivePlayer(tx *world.Tx, pos mgl64.Vec3, dist float64) bool {
	for p := range tx.Players() {
		if !spectator(p) && entityAlive(p) && p.Position().Sub(pos).LenSqr() < dist*dist {
			return true
		}
	}
	return false
}

// spawnNoCollision ports Level.noCollision for a spawn box: no block and no
// boat or shulker collides with it. Like BlockCollisions, which skips the
// cells of chunks that are not loaded, it takes those for empty: the cells it
// searches a block further than the box include those of the chunk beside the
// one a mob spawns at the edge of, which a newly generated chunk may have no
// neighbours loaded for.
func spawnNoCollision(tx *world.Tx, box cube.BBox) bool {
	for x := int(math.Floor(box.Min()[0])) - 1; x <= int(math.Ceil(box.Max()[0])); x++ {
		for y := int(math.Floor(box.Min()[1])) - 1; y <= int(math.Ceil(box.Max()[1])); y++ {
			for z := int(math.Floor(box.Min()[2])) - 1; z <= int(math.Ceil(box.Max()[2])); z++ {
				pos := cube.Pos{x, y, z}
				b, ok := tx.BlockLoaded(pos)
				if !ok {
					continue
				}
				for _, bb := range b.Model().BBox(pos, tx) {
					if bb.Translate(pos.Vec3()).IntersectsWith(box) {
						return false
					}
				}
			}
		}
	}
	for e := range tx.EntitiesWithin(box) {
		switch e.H().Type().EncodeEntity() {
		case "minecraft:boat", "minecraft:chest_boat", "minecraft:shulker":
			if e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) {
				return false
			}
		}
	}
	return true
}
