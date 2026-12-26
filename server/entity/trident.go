package entity

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
	"math"
	"time"
)

const (
	tridentBaseDamage       = 8.0
	loyaltyReturnDelay      = time.Second
	loyaltyCollectionRadius = 1.5
)

// NewTrident creates a new thrown trident entity using the provided configuration values.
func NewTrident(opts world.EntitySpawnOpts, owner world.Entity, stack item.Stack, loyaltyLevel, impalingLevel int, channeling bool) *world.EntityHandle {
	conf := tridentConf
	if owner != nil {
		conf.Owner = owner.H()
	}
	conf.PickupItem = stack
	conf.DisablePickup = stack.Empty()
	trident := tridentConfig{
		Projectile: conf,
		Item:       stack,
		Loyalty:    loyaltyLevel,
		Impaling:   impalingLevel,
		Channeling: channeling,
	}
	return opts.New(entityTridentType, trident)
}

var tridentConf = ProjectileBehaviourConfig{
	Gravity:               0.05,
	Drag:                  0.01,
	Damage:                tridentBaseDamage,
	Sound:                 sound.TridentHit{},
	SurviveBlockCollision: true,
}

// TridentConfig holds the configuration for a thrown trident entity.
type tridentConfig struct {
	Projectile ProjectileBehaviourConfig
	Item       item.Stack
	Loyalty    int
	Impaling   int
	Channeling bool
	Returning  bool
}

// Apply applies the configuration to the entity data.
func (conf tridentConfig) Apply(data *world.EntityData) {
	data.Data = conf.New()
}

// New creates a new TridentBehaviour from the configuration.
func (conf tridentConfig) New() *tridentBehaviour {
	behaviour := &tridentBehaviour{
		item:       conf.Item,
		loyalty:    conf.Loyalty,
		impaling:   conf.Impaling,
		channeling: conf.Channeling,
		returning:  conf.Returning,
	}
	projectile := conf.Projectile
	projectile.Hit = behaviour.hit
	if behaviour.impaling > 0 {
		impaling := behaviour.impaling
		projectile.bonusDamage = func(target world.Entity, tx *world.Tx) float64 {
			return enchantment.Impaling.Damage(impaling, target, tx)
		}
	}
	behaviour.ProjectileBehaviour = projectile.New()
	behaviour.item = behaviour.ProjectileBehaviour.conf.PickupItem
	return behaviour
}

// TridentBehaviour implements the behaviour for thrown trident entities.
type tridentBehaviour struct {
	*ProjectileBehaviour

	item       item.Stack
	loyalty    int
	impaling   int
	channeling bool
	returning  bool
}

// validLoyaltyOwner reports whether owner is present, alive, and not a spectator.
func validLoyaltyOwner(owner world.Entity) bool {
	if owner == nil || spectator(owner) {
		return false
	}
	if l, ok := owner.(Living); ok && l.Dead() {
		return false
	}
	return true
}

// Tick progresses the trident's behaviour.
func (b *tridentBehaviour) Tick(e *Ent, tx *world.Tx) *Movement {
	if b.loyalty > 0 && !b.returning {
		if b.ProjectileBehaviour.collided || e.Age() >= loyaltyReturnDelay {
			b.startReturn(tx)
		}
	}

	if b.returning {
		b.ProjectileBehaviour.collided = false
		b.ProjectileBehaviour.collisionPos = cube.Pos{}
		b.ProjectileBehaviour.conf.DisablePickup = true

		if owner := b.ProjectileBehaviour.owner(tx); validLoyaltyOwner(owner) {
			target := EyePosition(owner)
			startPos := e.data.Pos
			velBefore := e.data.Vel
			delta := target.Sub(startPos)
			dist := delta.Len()
			if dist > 0 {
				speed := enchantment.Loyalty.ReturnSpeed(b.loyalty)
				e.SetVelocity(delta.Normalize().Mul(speed))
			}
			if dist <= loyaltyCollectionRadius {
				if collector, ok := owner.(Collector); ok {
					if b.item.Empty() {
						tx.PlaySound(owner.Position(), sound.TridentReturn{})
						_ = e.CloseIn(tx)
						return nil
					}
					if n, ok := collector.Collect(b.item); ok && n > 0 {
						viewers := tx.Viewers(owner.Position())
						var actB world.Broadcast
						act := PickedUpAction{Collector: collector}
						for _, viewer := range viewers {
							if bv, ok := viewer.(world.EntityBroadcastViewer); ok {
								bv.ViewEntityActionShared(e, act, &actB)
							} else {
								viewer.ViewEntityAction(e, act)
							}
						}
						tx.ReleaseViewers(viewers)
						tx.PlaySound(owner.Position(), sound.TridentReturn{})
						_ = e.CloseIn(tx)
						return nil
					}
				}
				if !b.item.Empty() {
					tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: target}, b.item))
				}
				tx.PlaySound(target, sound.TridentReturn{})
				_ = e.CloseIn(tx)
				return nil
			}
			vel := e.data.Vel
			end := startPos.Add(vel)
			rot := e.data.Rot
			rotChanged := false
			if vel.LenSqr() > 0 {
				rot = cube.Rotation{
					mgl64.RadToDeg(math.Atan2(vel[0], vel[2])),
					mgl64.RadToDeg(math.Atan2(vel[1], math.Hypot(vel[0], vel[2]))),
				}
				rotChanged = true
			}
			b.ProjectileBehaviour.oldPos = startPos
			e.data.Pos = end
			e.data.Rot = rot
			viewers := tx.Viewers(startPos)
			return &Movement{
				v:          viewers,
				releaseTx:  tx,
				e:          e,
				pos:        end,
				vel:        vel,
				dpos:       vel,
				dvel:       vel.Sub(velBefore),
				rot:        rot,
				rotChanged: rotChanged,
			}
		} else {
			if !b.item.Empty() {
				tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: e.Position()}, b.item))
			}
			_ = e.CloseIn(tx)
			return nil
		}
	}

	movement := b.ProjectileBehaviour.Tick(e, tx)
	if b.returning {
		b.ProjectileBehaviour.close = false
	}
	return movement
}

func (b *tridentBehaviour) hit(e *Ent, tx *world.Tx, result trace.Result) {
	switch r := result.(type) {
	case trace.EntityResult:
		b.startReturn(tx)
	case trace.BlockResult:
		if b.channeling && tx.ThunderingAt(r.BlockPosition()) {
			if create := tx.World().EntityRegistry().Config().Lightning; create != nil {
				tx.AddEntity(create(world.EntitySpawnOpts{Position: r.Position()}))
			}
			tx.PlaySound(r.Position(), sound.TridentChanneling{})
		}
		b.startReturn(tx)
	}
}

func (b *tridentBehaviour) startReturn(tx *world.Tx) {
	if b.loyalty <= 0 || !validLoyaltyOwner(b.ProjectileBehaviour.owner(tx)) {
		return
	}
	b.returning = true
	b.ProjectileBehaviour.close = false
	b.ProjectileBehaviour.collided = false
	b.ProjectileBehaviour.collisionPos = cube.Pos{}
}

// TridentType is a world.EntityType implementation for thrown tridents.
var entityTridentType tridentType

type tridentType struct{}

func (t tridentType) Open(tx *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &Ent{tx: tx, handle: handle, data: data}
}

func (t tridentType) EncodeEntity() string { return "minecraft:thrown_trident" }

func (t tridentType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.25, 0, -0.25, 0.25, 0.35, 0.25)
}

func (t tridentType) DecodeNBT(m map[string]any, data *world.EntityData) {
	conf := tridentConf
	conf.DisablePickup = !nbtconv.Bool(m, "player")
	conf.PickupItem = item.MapNBT(m, "Item")
	conf.CollisionPosition = nbtconv.Pos(m, "StuckToBlockPos")
	trident := tridentConfig{
		Projectile: conf,
		Item:       conf.PickupItem,
		Loyalty:    int(nbtconv.Int32(m, "loyalty")),
		Impaling:   int(nbtconv.Int32(m, "impaling")),
		Channeling: nbtconv.Bool(m, "channeling"),
		Returning:  nbtconv.Bool(m, "returning"),
	}
	data.Data = trident.New()
	b := data.Data.(*tridentBehaviour).ProjectileBehaviour
	if ownerID, ok := nativeMobOwnerID(m); ok && ownerID != -1 {
		b.ownerID, b.ownerIDSet = ownerID, true
	}
	if extra := readNativeMobExtraState(m); extra != nil {
		if raw, ok := extra["OwnerUUID"].(string); ok {
			if id, err := uuid.Parse(raw); err == nil {
				b.ownerUUID = id
			}
		}
	}
}

func (t tridentType) EncodeNBT(data *world.EntityData) map[string]any {
	behaviour := data.Data.(*tridentBehaviour)
	b := behaviour.ProjectileBehaviour
	m := map[string]any{
		"Damage":     float32(b.conf.Damage),
		"player":     boolByte(!b.conf.DisablePickup),
		"loyalty":    int32(behaviour.loyalty),
		"impaling":   int32(behaviour.impaling),
		"channeling": boolByte(behaviour.channeling),
		"returning":  boolByte(behaviour.returning),
	}
	if !behaviour.item.Empty() {
		m["Item"] = item.WriteNBT(behaviour.item)
	}
	if behaviour.collided {
		m["StuckToBlockPos"] = nbtconv.PosToInt32Slice(behaviour.collisionPos)
	}
	ownerID := int64(-1)
	if b.conf.Owner != nil {
		ownerID = b.conf.Owner.UniqueID()
		if id := b.conf.Owner.UUID(); id != uuid.Nil {
			m = mergeNativeMobExtraState(m, map[string]any{"OwnerUUID": id.String()})
		}
	} else {
		if b.ownerIDSet {
			ownerID = b.ownerID
		}
		if b.ownerUUID != uuid.Nil {
			m = mergeNativeMobExtraState(m, map[string]any{"OwnerUUID": b.ownerUUID.String()})
		}
	}
	return setNativeMobOwnerID(m, ownerID)
}
