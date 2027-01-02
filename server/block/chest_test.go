package block

import (
	"sync/atomic"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type reentrySoundViewer struct {
	world.NopViewer
	onSound func()
}

func (v *reentrySoundViewer) ViewSound(mgl64.Vec3, world.Sound) {
	if v.onSound != nil {
		v.onSound()
	}
}

func (*reentrySoundViewer) ViewSlotChange(int, item.Stack) {}

func TestChestAndShulkerAddRemoveViewerDoNotDeadlockOnSound(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	var calls atomic.Int32
	v := &reentrySoundViewer{}
	loader := world.NewLoader(2, w, v)
	t.Cleanup(func() { <-w.Exec(func(tx *world.Tx) { loader.Close(tx) }) })
	<-w.Exec(func(tx *world.Tx) {
		loader.Move(tx, pos.Vec3Centre())
		loader.Load(tx, 1)
	})

	// ViewSound may call Opened again on the same chest.
	<-w.Exec(func(tx *world.Tx) {
		c := NewChest()
		tx.SetBlock(pos, c, nil)
		v.onSound = func() {
			calls.Add(1)
			_ = c.Opened()
		}
		c.AddViewer(v, tx, pos)
		c.RemoveViewer(v, tx, pos)
	})
	if calls.Load() != 2 {
		t.Fatalf("chest sound callbacks = %d, want 2", calls.Load())
	}

	// ViewSound may acquire the shulker box viewer lock again.
	calls.Store(0)
	<-w.Exec(func(tx *world.Tx) {
		s := NewShulkerBox()
		tx.SetBlock(pos, s, nil)
		v.onSound = func() {
			calls.Add(1)
			s.viewerMu.RLock()
			s.viewerMu.RUnlock()
		}
		s.AddViewer(v, tx, pos)
		s.RemoveViewer(v, tx, pos)
	})
	if calls.Load() != 1 {
		t.Fatalf("shulker sound callbacks = %d, want 1", calls.Load())
	}
}

func TestChestCancelledPlacementDoesNotPairNeighbour(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	existingPos := cube.Pos{0, 65, 0}
	placedPos := cube.Pos{0, 65, 1}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 64, 0}, Stone{}, nil)
		tx.SetBlock(cube.Pos{0, 64, 1}, Stone{}, nil)
		c := NewChest()
		c.Facing = cube.East
		tx.SetBlock(existingPos, c, nil)

		u := &placementTestUser{
			pistonTestUser: pistonTestUser{rot: cube.Rotation{90, 0}},
			tx:             tx,
			allow:          func(cube.Pos) bool { return false },
		}
		if (Chest{}).UseOnBlock(cube.Pos{0, 64, 1}, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("cancelled chest placement returned true")
		}
		if got := tx.Block(existingPos).(Chest); got.Paired() {
			t.Fatal("neighbour chest was paired even though placement was cancelled")
		}
		if _, air := tx.Block(placedPos).(Air); !air {
			t.Fatalf("cancelled placement left %T at %v", tx.Block(placedPos), placedPos)
		}
	})
}

func TestChestPairAndUnpairClearOldInventories(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	posA, posB := cube.Pos{0, 64, 0}, cube.Pos{0, 64, 1}
	<-w.Exec(func(tx *world.Tx) {
		a := NewChest()
		a.Facing = cube.East
		b := NewChest()
		b.Facing = cube.East
		oldAInv, oldBInv := a.inventory, b.inventory
		_ = oldAInv.SetItem(0, item.NewStack(item.Diamond{}, 4))
		_ = oldBInv.SetItem(0, item.NewStack(item.GoldIngot{}, 2))
		tx.SetBlock(posA, a, nil)
		tx.SetBlock(posB, b, nil)

		pa, pb, ok := a.pair(tx, posA, posB, a)
		if !ok {
			t.Fatal("pair failed")
		}
		if !oldAInv.Empty() || !oldBInv.Empty() {
			t.Fatal("old single chest inventories were not cleared on pair")
		}
		pairedA, pairedB := pa.(Chest), pb.(Chest)
		oldPairInv := pairedA.pairInv
		oldPairedAInv, oldPairedBInv := pairedA.inventory, pairedB.inventory
		tx.SetBlock(posA, pairedA, nil)
		tx.SetBlock(posB, pairedB, nil)

		ua, ub, ok := pairedA.unpair(tx, posA, pairedA)
		if !ok {
			t.Fatal("unpair failed")
		}
		if !oldPairInv.Empty() || !oldPairedAInv.Empty() || !oldPairedBInv.Empty() {
			t.Fatal("old double chest inventories were not cleared on unpair")
		}
		if st, _ := ua.(Chest).inventory.Item(0); st.Count() != 4 {
			t.Fatalf("unpaired half A lost items: %v", st)
		}
		if st, _ := ub.(Chest).inventory.Item(0); st.Count() != 2 {
			t.Fatalf("unpaired half B lost items: %v", st)
		}
	})
}

func TestCopperChestPairing(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	user := &pistonTestUser{rot: cube.Rotation{0, 0}}

	<-w.Exec(func(tx *world.Tx) {
		p1 := cube.Pos{0, 64, 0}
		p2 := p1.Side(user.Rotation().Direction().Opposite().RotateRight().Face())
		tx.SetBlock(p1.Side(cube.FaceDown), Stone{}, nil)
		tx.SetBlock(p2.Side(cube.FaceDown), Stone{}, nil)

		c1 := NewCopperChest()
		c1.UseOnBlock(p1.Side(cube.FaceDown), cube.FaceUp, mgl64.Vec3{}, tx, user, &item.UseContext{})
		if _, ok := tx.Block(p1).(CopperChest); !ok {
			t.Fatalf("failed to place first copper chest, got %T", tx.Block(p1))
		}
		c2 := NewCopperChest()
		c2.UseOnBlock(p2.Side(cube.FaceDown), cube.FaceUp, mgl64.Vec3{}, tx, user, &item.UseContext{})
		if _, ok := tx.Block(p2).(CopperChest); !ok {
			t.Fatalf("failed to place second copper chest, got %T", tx.Block(p2))
		}
		b1 := tx.Block(p1).(CopperChest)
		b2 := tx.Block(p2).(CopperChest)
		if !b1.Paired() || !b2.Paired() {
			t.Fatalf("copper chests did not pair: b1.Paired=%v b2.Paired=%v", b1.Paired(), b2.Paired())
		}
		if inv := b1.Inventory(tx, p1); inv.Size() != 54 {
			t.Fatalf("paired copper chest inventory size = %d, want 54", inv.Size())
		}
	})
}
