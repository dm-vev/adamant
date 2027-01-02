package entity

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestTNTRespectsTNTExplodesFalse(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		if err := tx.World().SetGameRule("tnt_explodes", false); err != nil {
			t.Fatalf("SetGameRule: %v", err)
		}
		stonePos := cube.Pos{1, 64, 0}
		tx.SetBlock(stonePos, block.Stone{}, nil)
		tnt := tx.AddEntity(NewTNT(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, time.Second/20, nil)).(*tntEntity)
		tnt.Tick(tx, 1)
		if !tnt.H().Closed() {
			t.Fatal("expected TNT entity to close when fuse expires")
		}
		if _, ok := tx.Block(stonePos).(block.Stone); !ok {
			t.Fatal("TNT destroyed blocks while tnt_explodes=false")
		}
	})
}

type flintAndSteelUser struct {
	world.Entity
	mode world.GameMode
}

func (p *flintAndSteelUser) GameMode() world.GameMode { return p.mode }

func (p *flintAndSteelUser) HeldItems() (item.Stack, item.Stack) {
	return item.NewStack(item.FlintAndSteel{}, 1), item.Stack{}
}
func (p *flintAndSteelUser) SetHeldItems(item.Stack, item.Stack) {}
func (p *flintAndSteelUser) UsingItem() bool                     { return false }
func (p *flintAndSteelUser) ReleaseItem()                        {}
func (p *flintAndSteelUser) UseItem()                            {}

type fireChargeUser struct {
	world.Entity
}

func (u *fireChargeUser) HeldItems() (item.Stack, item.Stack) {
	return item.NewStack(item.FireCharge{}, 1), item.Stack{}
}
func (u *fireChargeUser) SetHeldItems(item.Stack, item.Stack) {}
func (u *fireChargeUser) UsingItem() bool                     { return false }
func (u *fireChargeUser) ReleaseItem()                        {}
func (u *fireChargeUser) UseItem()                            {}

func TestMinecartTNTGameRuleAndItemConsumption(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		if err := tx.World().SetGameRule("tnt_explodes", false); err != nil {
			t.Fatal(err)
		}
		cart := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(entityTNTMinecartType, tntMinecartConf)).(*minecartTNT)
		flintUser := &flintAndSteelUser{Entity: cart, mode: world.GameModeSurvival}
		ctx := &item.UseContext{}
		if cart.Interact(tx, flintUser, ctx) {
			t.Fatal("minecartTNT ignited while tnt_explodes=false")
		}
		cart.tnt().Activate(cart.Ent, tx, true)
		if cart.tnt().Ignited() {
			t.Fatal("minecartTNT activated while tnt_explodes=false")
		}
		// Stone directly beside cart must survive explode() when tnt_explodes=false.
		stonePos := cube.Pos{1, 65, 0}
		tx.SetBlock(stonePos, block.Stone{}, nil)
		cart.tnt().explode(cart.Ent, tx, 0)
		if _, stillStone := tx.Block(stonePos).(block.Stone); !stillStone {
			t.Fatal("minecartTNT exploded blocks while tnt_explodes=false")
		}

		// Re-enable tnt_explodes: consumes igniter item and rejects re-ignition.
		if err := tx.World().SetGameRule("tnt_explodes", true); err != nil {
			t.Fatal(err)
		}
		ctx = &item.UseContext{}
		if !cart.Interact(tx, flintUser, ctx) {
			t.Fatal("minecartTNT failed to ignite with flint and steel")
		}
		if ctx.Damage != 1 || !cart.tnt().Ignited() {
			t.Fatalf("expected cart ignited and flint damaged by 1, got ignited=%v damage=%d", cart.tnt().Ignited(), ctx.Damage)
		}
		cart.tnt().fuse = 12
		if cart.Interact(tx, flintUser, &item.UseContext{}) {
			t.Fatal("minecartTNT allowed re-ignition while fuse >= 0")
		}
		if cart.tnt().fuse != 12 {
			t.Fatalf("re-ignition reset fuse from 12 to %d", cart.tnt().fuse)
		}

		// Fire charge consumes 1 count.
		cart2 := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{4.5, 65, 0.5}}.New(entityTNTMinecartType, tntMinecartConf)).(*minecartTNT)
		fcCtx := &item.UseContext{}
		if !cart2.Interact(tx, &fireChargeUser{Entity: cart2}, fcCtx) {
			t.Fatal("minecartTNT failed to ignite with fire charge")
		}
		if fcCtx.CountSub != 1 {
			t.Fatalf("fire charge CountSub = %d, want 1", fcCtx.CountSub)
		}
	})
}
