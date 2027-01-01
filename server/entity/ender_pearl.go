package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// NewEnderPearl creates an EnderPearl entity. EnderPearl is a smooth, greenish-
// blue item used to teleport.
func NewEnderPearl(opts world.EntitySpawnOpts, owner world.Entity) *world.EntityHandle {
	conf := enderPearlConf
	conf.Owner = ownerHandle(owner)
	return opts.New(EnderPearlType, conf)
}

var enderPearlConf = ProjectileBehaviourConfig{
	Gravity:  0.03,
	Drag:     0.01,
	Particle: particle.EndermanTeleport{},
	Sound:    sound.Teleport{},
	Hit:      teleport,
}

// teleporter represents a living entity that can teleport.
type teleporter interface {
	// Teleport teleports the entity to the position given.
	Teleport(pos mgl64.Vec3)
	Living
}

// teleport ports ThrownEnderpearl.onHit: the owner, if alive, in the same
// world and not sleeping, is teleported to where the pearl was when the tick
// began, so not into the block hit, and takes 5 ender pearl damage, a fall;
// a player owner may leave an endermite behind 5% of the time where monsters
// spawn.
func teleport(e *Ent, tx *world.Tx, _ trace.Result) {
	behaviour := e.Behaviour().(*ProjectileBehaviour)
	ownerHandle := behaviour.Owner()
	if owner, ok := ownerHandle.Entity(tx); ok {
		teleportOwnerInTx(owner, tx, behaviour.oldPos)
		return
	}
	if !behaviour.PortalTravel() || ownerHandle == nil {
		return
	}
	destWorld := tx.World()
	dest := behaviour.oldPos
	fallDamage := destWorld.FallDamage()
	ownerHandle.Do(func(ownerTx *world.Tx, owner world.Entity) {
		if ownerTx.World() == destWorld {
			teleportOwnerInTx(owner, ownerTx, dest)
			return
		}
		if !canPearlTeleportOwner(owner) {
			return
		}
		tp, ok := owner.(interface {
			TeleportToWorld(*world.Tx, *world.World, mgl64.Vec3)
		})
		if !ok {
			return
		}
		tp.TeleportToWorld(ownerTx, destWorld, dest)
		destWorld.Do(func(dtx *world.Tx) {
			moved, ok := ownerHandle.Entity(dtx)
			if !ok {
				return
			}
			if f, ok := moved.(interface{ ResetFallDistance() }); ok {
				f.ResetFallDistance()
			}
			if living, ok := moved.(Living); ok && isPlayerEntity(moved) && fallDamage {
				living.Hurt(5, FallDamageSource{})
			}
			dtx.PlaySound(dest, sound.Teleport{})
		})
	})
}

func canPearlTeleportOwner(owner world.Entity) bool {
	user, ok := owner.(teleporter)
	if !ok || user.Dead() {
		return false
	}
	if s, ok := owner.(interface{ Sleeping() (cube.Pos, bool) }); ok {
		if _, sleeping := s.Sleeping(); sleeping {
			return false
		}
	}
	return true
}

func teleportOwnerInTx(owner world.Entity, tx *world.Tx, dest mgl64.Vec3) {
	if !canPearlTeleportOwner(owner) {
		return
	}
	user := owner.(teleporter)
	if isPlayerEntity(owner) {
		if tx.RegionRandom().NextFloat() < .05 && tx.World().GameRuleBool("spawn_monsters") && tx.World().Difficulty() != world.DifficultyPeaceful {
			tx.AddEntity(NewEndermite(world.EntitySpawnOpts{Position: owner.Position(), Rotation: owner.Rotation(), SpawnReason: "ender_pearl"}))
		}
	}
	user.Teleport(dest)
	if f, ok := owner.(interface{ ResetFallDistance() }); ok {
		f.ResetFallDistance()
	}
	if isPlayerEntity(owner) && tx.World().FallDamage() {
		user.Hurt(5, FallDamageSource{})
	}
	tx.PlaySound(dest, sound.Teleport{})
}

// EnderPearlType is a world.EntityType implementation for EnderPearl.
var EnderPearlType enderPearlType

type enderPearlType struct{}

func (t enderPearlType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &Ent{tx: tx, handle: handle, data: data}
}

func (enderPearlType) EncodeEntity() string { return "minecraft:ender_pearl" }
func (enderPearlType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.125, 0, -0.125, 0.125, 0.25, 0.125)
}
func (enderPearlType) DecodeNBT(_ map[string]any, data *world.EntityData) {
	data.Data = enderPearlConf.New()
}
func (enderPearlType) EncodeNBT(*world.EntityData) map[string]any { return nil }
