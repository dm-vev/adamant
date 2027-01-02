package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type sulfurCubeHolder struct {
	*Cow
	held item.Stack
}

func (h *sulfurCubeHolder) HeldItems() (item.Stack, item.Stack) { return h.held, item.Stack{} }

func TestSulfurCubeTNTDetonationNoDupeNoSplit(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		tnt := item.NewStack(block.TNT{}, 1)
		h := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(SulfurCubeType, SulfurCubeBehaviourConfig{
			Size:     2,
			BodyItem: tnt,
			Fuse:     1,
		})).H()
		scEnt, _ := h.Entity(tx)
		sc := scEnt.(*SulfurCube)
		sc.b().Tick(sc.Ent, tx)

		if !sc.Dead() || !h.Closed() {
			t.Fatal("expected detonated sulfur cube to be dead and closed")
		}
		if sc.b().fuse != -1 {
			t.Fatalf("fuse after detonation = %d, want -1", sc.b().fuse)
		}
		if !sc.b().bodyItem.Empty() {
			t.Fatalf("bodyItem after detonation = %v, want empty", sc.b().bodyItem)
		}
		for e := range tx.Entities() {
			if e.H().Type().EncodeEntity() == "minecraft:sulfur_cube" {
				t.Fatalf("detonated TNT sulfur cube split into another cube: %v", e.H().UniqueID())
			}
			if ib, ok := e.(*Ent); ok {
				if itemB, ok := ib.Behaviour().(*ItemBehaviour); ok {
					name, _ := itemB.Item().Item().EncodeItem()
					if name == "minecraft:tnt" {
						t.Fatal("detonated TNT sulfur cube duped TNT item")
					}
				}
			}
		}
	})
}

func TestSulfurCubeRejectsPrimedAndDeadAcceptEquip(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		sc := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(SulfurCubeType, SulfurCubeBehaviourConfig{
			Size:     2,
			BodyItem: item.NewStack(block.TNT{}, 1),
			Fuse:     60,
		})).(*SulfurCube)
		holder := &sulfurCubeHolder{
			Cow:  tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{1, 0, 0})})).(*Cow),
			held: item.NewStack(block.Slime{}, 1),
		}
		ctx := &item.UseContext{}
		if sc.EquipItem(holder.held) {
			t.Fatal("primed sulfur cube accepted EquipItem")
		}
		if sc.AcceptItem(holder, tx, ctx) {
			t.Fatal("primed sulfur cube accepted AcceptItem")
		}
		if ctx.CountSub != 0 {
			t.Fatalf("ctx.CountSub = %d, want 0", ctx.CountSub)
		}

		// Also reject dead cube.
		sc.b().fuse = -1
		sc.b().dead = true
		if sc.EquipItem(holder.held) {
			t.Fatal("dead sulfur cube accepted EquipItem")
		}
		if sc.AcceptItem(holder, tx, ctx) {
			t.Fatal("dead sulfur cube accepted AcceptItem")
		}
	})
}

func TestSulfurCubeClampedMapAndKnockbackNoNaN(t *testing.T) {
	t.Parallel()
	if got := clampedMap(5, 3, 3, -1, 1); got != -1 || math.IsNaN(got) {
		t.Fatalf("clampedMap equal bounds = %v, want -1", got)
	}

	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 65, 0.5}
		sc := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(SulfurCubeType, SulfurCubeBehaviourConfig{
			Size:     2,
			BodyItem: item.NewStack(block.Slime{}, 1),
		})).(*SulfurCube)
		attacker := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos})).(*Cow)
		sc.b().hitBy = attacker
		sc.b().hitDamage = 2
		sc.KnockBack(pos, 0.4, 0.4)
		vel := sc.Velocity()
		for i := range 3 {
			if math.IsNaN(vel[i]) || math.IsInf(vel[i], 0) {
				t.Fatalf("KnockBack produced non-finite velocity: %v", vel)
			}
		}
	})
}
