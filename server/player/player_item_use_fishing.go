package player

import (
	"math"
	"math/rand/v2"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// IsFishing reports if the player currently has an active fishing hook.
func (p *Player) IsFishing() bool {
	return p.fishingEntity(p.tx) != nil
}

func (p *Player) fishingEntity(tx *world.Tx) world.Entity {
	if p.fishingHook == nil || tx.Closed() {
		return nil
	}
	if hook, ok := p.fishingHook.Entity(tx); ok {
		return hook
	}
	// Retire a detached handle, but keep a live hook that is temporarily
	// outside this transaction's region. Close refuses handles still in a world.
	if p.fishingHook.Close() == nil {
		p.fishingHook = nil
	}
	return nil
}

// StartFishing casts a new fishing hook if possible.
func (p *Player) StartFishing(tx *world.Tx, rod item.Stack) bool {
	if tx.Closed() || rod.Empty() {
		return false
	}
	// A hook outside the current region still prevents a second cast.
	if p.fishingEntity(tx) != nil || p.fishingHook != nil {
		return false
	}
	create := tx.World().EntityRegistry().Config().FishingHook
	if create == nil {
		return false
	}
	// FishingHook(Player, ...): the hook starts 0.3 to the side of the eyes
	// and flies where the player looks at about 0.6, the vertical part of
	// its direction clamped to five times the horizontal.
	yaw, pitch := mgl64.DegToRad(p.Rotation().Yaw()), mgl64.DegToRad(p.Rotation().Pitch())
	yCos, ySin := math.Cos(-yaw-math.Pi), math.Sin(-yaw-math.Pi)
	xCos, xSin := -math.Cos(-pitch), math.Sin(-pitch)
	pos := mgl64.Vec3{p.Position()[0] - ySin*0.3, p.Position()[1] + p.EyeHeight(), p.Position()[2] - yCos*0.3}
	var vy float64
	switch {
	case math.Abs(xCos) > 1e-6:
		vy = max(min(-(xSin/xCos), 5), -5)
	case xSin > 0:
		vy = 5
	default:
		vy = -5
	}
	dir := mgl64.Vec3{-ySin, vy, -yCos}
	dist := dir.Len()
	triangle := func() float64 { return 0.5 + 0.0103365*(rand.Float64()-rand.Float64()) }
	velocity := mgl64.Vec3{dir[0] * (0.6/dist + triangle()), dir[1] * (0.6/dist + triangle()), dir[2] * (0.6/dist + triangle())}
	handle := create(world.EntitySpawnOpts{Position: pos, Velocity: velocity}, p, rod)
	if handle == nil {
		return false
	}
	tx.AddEntity(handle)
	p.fishingHook = handle
	return true
}

// StopFishing stops fishing for the player and optionally reels in the
// hook, as FishingHook.retrieve. It returns the durability the rod loses.
func (p *Player) StopFishing(tx *world.Tx, reel bool) int {
	ent := p.fishingEntity(tx)
	if ent == nil {
		return 0
	}
	p.fishingHook = nil
	hook, ok := ent.(*entity.Ent)
	if !ok {
		_ = ent.Close()
		return 0
	}
	behaviour, ok := hook.Behaviour().(*entity.FishingHookBehaviour)
	if !ok || !reel {
		_ = hook.CloseIn(tx)
		return 0
	}
	damage, err := behaviour.Retrieve(hook, tx)
	if err != nil {
		p.log.Error("failed to resolve Java fishing loot", "err", err)
	}
	return damage
}
