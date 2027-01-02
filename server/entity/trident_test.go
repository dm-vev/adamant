package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestTridentOwnerNBTRoundTrip(t *testing.T) {
	t.Parallel()
	ownerID := uuid.New()
	data := &world.EntityData{Data: tridentConfig{Projectile: tridentConf, Loyalty: 3, Impaling: 5, Channeling: true}.New()}
	b := data.Data.(*tridentBehaviour).ProjectileBehaviour
	b.ownerUUID = ownerID
	b.ownerID, b.ownerIDSet = 42, true

	encoded := entityTridentType.EncodeNBT(data)
	decoded := &world.EntityData{}
	entityTridentType.DecodeNBT(encoded, decoded)
	got := decoded.Data.(*tridentBehaviour).ProjectileBehaviour
	if got.ownerUUID != ownerID {
		t.Fatalf("decoded ownerUUID = %v, want %v", got.ownerUUID, ownerID)
	}
	if !got.ownerIDSet || got.ownerID != 42 {
		t.Fatalf("decoded ownerID = (%d, %v), want (42, true)", got.ownerID, got.ownerIDSet)
	}
}

func TestTridentImpalingCombinedIntoSingleHurt(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Water{Depth: 8, Still: true}, nil)
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos.Vec3Middle()})).(Living)
		trident := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: pos.Vec3Middle(), Velocity: mgl64.Vec3{1, 0, 0}}, nil, item.NewStack(item.Trident{}, 1), 0, 5, false)).(*Ent)
		tb := trident.Behaviour().(*tridentBehaviour)
		before := cow.Health()
		tb.hitEntity(cow, trident, mgl64.Vec3{1, 0, 0}, "", tx)
		dealt := before - cow.Health()
		// Base trident damage is 8 * 1 = 8, Impaling V adds 12.5 -> 20.5 total (clamped by cow max health).
		if dealt <= tridentBaseDamage {
			t.Fatalf("Impaling bonus not combined into single Hurt: dealt %v (base %v)", dealt, tridentBaseDamage)
		}
	})
}

func TestTridentSurvivingBlockHitInvokesHitCallback(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{1, 64, 0}, block.Stone{}, nil)
		owner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{-4, 64, 0.5}}))
		trident := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64.5, 0.5}, Velocity: mgl64.Vec3{1.0, 0, 0}}, owner, item.NewStack(item.Trident{}, 1), 3, 0, true)).(*Ent)
		tb := trident.Behaviour().(*tridentBehaviour)
		tb.ProjectileBehaviour.Tick(trident, tx)
		if !tb.returning {
			t.Fatal("SurviveBlockCollision returned early without invoking trident hit callback")
		}
	})
}

func TestReturningTridentBypassesBlockAndEntityCollisions(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	var lightningCount int
	w.EntityRegistry().Config().Lightning = func(opts world.EntitySpawnOpts) *world.EntityHandle {
		lightningCount++
		return NewItem(opts, item.NewStack(item.Stick{}, 1))
	}
	mustDo(t, w, func(tx *world.Tx) {
		owner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Cow)
		// Wall directly between trident and owner.
		for y := 64; y <= 67; y++ {
			tx.SetBlock(cube.Pos{3, y, 0}, block.Stone{}, nil)
		}
		th := NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{6.5, 65.5, 0.5}}, owner, item.NewStack(item.Trident{}, 1), 3, 0, true)
		trident := tx.AddEntity(th).(*Ent)
		b := trident.Behaviour().(*tridentBehaviour)
		b.startReturn(tx)
		start := trident.Position()
		m := b.Tick(trident, tx)
		if m == nil {
			t.Fatal("expected non-nil Movement while Loyalty trident returns")
		}
		m.Send()
		if trident.Position()[0] >= start[0] {
			t.Fatalf("returning trident did not move toward owner: start=%v end=%v", start, trident.Position())
		}
		if lightningCount != 0 {
			t.Fatalf("returning Channeling trident triggered %d lightning strikes", lightningCount)
		}
		// Continue ticking straight through the solid wall.
		for range 30 {
			if trident.H().Closed() {
				break
			}
			mv := b.Tick(trident, tx)
			if mv != nil {
				mv.Send()
			}
		}
		if lightningCount != 0 {
			t.Fatalf("returning Channeling trident triggered %d lightning strikes through wall", lightningCount)
		}
		if !trident.H().Closed() {
			t.Fatalf("returning Loyalty trident stalled at %v instead of returning to owner at %v", trident.Position(), owner.Position())
		}
	})
}

func TestLoyaltyTridentInvalidAndLostOwner(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		// Dead owner prevents starting return.
		deadOwner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		deadOwner.Hurt(1000, VoidDamageSource{})
		t1 := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 0.5}}, deadOwner, item.NewStack(item.Trident{}, 1), 3, 0, false)).(*Ent)
		b1 := t1.Behaviour().(*tridentBehaviour)
		b1.startReturn(tx)
		if b1.returning {
			t.Fatal("loyalty trident started returning to a dead owner")
		}

		// Already-returning trident drops its item and closes when owner is lost.
		liveOwner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*Cow)
		t2 := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 0.5}}, liveOwner, item.NewStack(item.Trident{}, 1), 3, 0, false)).(*Ent)
		b2 := t2.Behaviour().(*tridentBehaviour)
		b2.startReturn(tx)
		if !b2.returning {
			t.Fatal("expected trident to start returning to live owner")
		}
		_ = liveOwner.CloseIn(tx)
		b2.Tick(t2, tx)
		if !t2.H().Closed() {
			t.Fatal("returning trident did not close after losing owner")
		}
		items := 0
		for ent := range tx.EntitiesWithin(cube.Box(-2, 62, -2, 8, 68, 3)) {
			if e, ok := ent.(*Ent); ok {
				if ib, ok := e.Behaviour().(*ItemBehaviour); ok {
					if name, _ := ib.Item().Item().EncodeItem(); name == "minecraft:trident" {
						items++
					}
				}
			}
		}
		if items != 1 {
			t.Fatalf("expected 1 dropped trident item after losing owner, got %d", items)
		}
	})
}
