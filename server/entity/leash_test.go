package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestLeashAttachBreakAndFenceKnotLifecycle(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	mobHandle := NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}})
	holderHandle := NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, .5}})
	<-w.Exec(func(tx *world.Tx) {
		mob := tx.AddEntity(mobHandle).(*Cow)
		holder := tx.AddEntity(holderHandle)
		if !mob.AttachLeash(holder, tx) || mob.HolderLeashID() != holderHandle.UniqueID() {
			t.Fatal("lead attachment did not persist the holder ID")
		}
		encoded := CowType.EncodeNBT(mob.data)
		if encoded[leashHolderKey] != holderHandle.UniqueID() {
			t.Fatalf("encoded leash holder = %v, want %d", encoded[leashHolderKey], holderHandle.UniqueID())
		}
	})

	<-w.Exec(func(tx *world.Tx) {
		holder, _ := holderHandle.Entity(tx)
		holder.(*Cow).Teleport(mgl64.Vec3{11.5, 65, .5})
		mob, _ := mobHandle.Entity(tx)
		tickLeash(mob.(*Cow).Ent, tx, nil)
		if got := mob.(*Cow).HolderLeashID(); got != 0 {
			t.Fatalf("leash holder after moving 11 blocks = %d, want detached", got)
		}
		if got := countLeashDrops(tx); got != 1 {
			t.Fatalf("lead drops after leash break = %d, want 1", got)
		}
	})

	fencePos := cube.Pos{0, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(fencePos, block.WoodFence{}, nil)
		mob, _ := mobHandle.Entity(tx)
		holder, _ := holderHandle.Entity(tx)
		if !mob.(*Cow).AttachLeash(holder, tx) {
			t.Fatal("could not reattach cow")
		}
		if !tieLeashedEntities(fencePos, tx, holder) {
			t.Fatal("tying a held cow to a fence did not create a knot")
		}
		id := mob.(*Cow).HolderLeashID()
		if id == 0 || id == holderHandle.UniqueID() {
			t.Fatalf("cow holder after tying = %d, want knot ID", id)
		}
		var knot *leashKnot
		for candidate := range tx.Entities() {
			if k, ok := candidate.(*leashKnot); ok && k.H().UniqueID() == id {
				knot = k
				break
			}
		}
		if knot == nil {
			t.Fatal("fence knot entity was not registered in the world")
		}
		tx.SetBlock(fencePos, block.Air{}, nil)
		knot.Tick(tx, tx.CurrentTick())
		if got := mob.(*Cow).HolderLeashID(); got != 0 {
			t.Fatalf("holder after fence removal = %d, want detached", got)
		}
		if got := countLeashDrops(tx); got != 2 {
			t.Fatalf("lead drops after fence removal = %d, want 2 total", got)
		}
	})
}

func countLeashDrops(tx *world.Tx) int {
	count := 0
	for e := range tx.Entities() {
		if e.H() != nil && e.H().Type().EncodeEntity() == "minecraft:item" {
			count++
		}
	}
	return count
}

// TestTyingLeadsReusesTheKnot follows LeadItem.bindPlayerMobs: tying more
// mobs to a fence uses the knot already there, and mobs led from farther
// than 16 blocks are not gathered.
func TestTyingLeadsReusesTheKnot(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		fencePos := cube.Pos{0, 64, 0}
		tx.SetBlock(fencePos, block.WoodFence{}, nil)
		holder := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, 64, .5}}))
		for i, x := range []float64{4.5, 6.5, 30.5} {
			cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, .5}})).(*Cow)
			cow.AttachLeash(holder, tx)
			if i < 2 && !tieLeashedEntities(fencePos, tx, holder) {
				t.Fatalf("could not tie cow %d", i)
			}
		}
		knots := 0
		for e := range tx.Entities() {
			if _, ok := e.(*leashKnot); ok {
				knots++
			}
		}
		if knots != 1 {
			t.Fatalf("%d knots on one fence, want 1", knots)
		}
		if tieLeashedEntities(fencePos, tx, holder) {
			t.Fatal("tied a cow led from 30 blocks away")
		}
	})
}

type leashSpectatorType struct{}

func (leashSpectatorType) EncodeEntity() string { return "test:spectator" }
func (leashSpectatorType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
}
func (leashSpectatorType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &leashSpectator{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (leashSpectatorType) DecodeNBT(map[string]any, *world.EntityData) {}
func (leashSpectatorType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type leashSpectator struct{ *Ent }

func (*leashSpectator) GameMode() world.GameMode { return world.GameModeSpectator }

func countDroppedLeads(tx *world.Tx) int {
	count := 0
	for e := range tx.Entities() {
		if ent, ok := e.(*Ent); ok {
			if ib, ok := ent.Behaviour().(*ItemBehaviour); ok {
				if name, _ := ib.Item().Item().EncodeItem(); name == "minecraft:lead" {
					count += ib.Item().Count()
				}
			}
		}
	}
	return count
}

func TestLeashLifecycleFixes(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		// A dead holder releases the leash and drops one lead.
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Cow)
		holder := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}})).(*Cow)
		cow.AttachLeash(holder, tx)
		holder.behaviour().health.AddHealth(-holder.MaxHealth())
		tickLeash(cow.Ent, tx, nil)
		if cow.HolderLeashID() != 0 {
			t.Fatal("cow stayed leashed to dead holder")
		}
		if got := countDroppedLeads(tx); got != 1 {
			t.Fatalf("lead drops after dead holder = %d, want 1", got)
		}

		// A spectator cannot hold a leash.
		spec := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}}.New(leashSpectatorType{}, emptyEntityConfig{}))
		cow.AttachLeash(spec, tx)
		tickLeash(cow.Ent, tx, nil)
		if cow.HolderLeashID() != 0 {
			t.Fatal("cow stayed leashed to spectator holder")
		}
		if got := countDroppedLeads(tx); got != 2 {
			t.Fatalf("lead drops after spectator holder = %d, want 2", got)
		}

		// Death of the leashed mob drops its lead via CloseIn.
		aliveHolder := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}})).(*Cow)
		cow2 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Cow)
		cow2.AttachLeash(aliveHolder, tx)
		cow2.Hurt(100, VoidDamageSource{})
		if cow2.HolderLeashID() != 0 {
			t.Fatal("dead cow still has HolderLeashID")
		}
		if got := countDroppedLeads(tx); got != 3 {
			t.Fatalf("lead drops after leashed mob died = %d, want 3", got)
		}

		// Attacking or interacting with the knot releases its mobs and closes it.
		fencePos := cube.Pos{5, 64, 5}
		tx.SetBlock(fencePos, block.WoodFence{}, nil)
		cow3 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 5.5}})).(*Cow)
		cow3.AttachLeash(aliveHolder, tx)
		if !tieLeashedEntities(fencePos, tx, aliveHolder) {
			t.Fatal("failed to tie cow3")
		}
		knotID := cow3.HolderLeashID()
		knotEnt, ok := tx.EntityByUniqueID(knotID)
		if !ok {
			t.Fatal("missing knot")
		}
		knotEnt.(*leashKnot).Attack(aliveHolder, tx)
		if cow3.HolderLeashID() != 0 || !knotEnt.H().Closed() {
			t.Fatal("leashKnot.Attack did not release mob and close knot")
		}
		if got := countDroppedLeads(tx); got != 4 {
			t.Fatalf("lead drops after knot Attack = %d, want 4", got)
		}

		cow4 := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 5.5}})).(*Cow)
		cow4.AttachLeash(aliveHolder, tx)
		if !tieLeashedEntities(fencePos, tx, aliveHolder) {
			t.Fatal("failed to tie cow4")
		}
		knotID = cow4.HolderLeashID()
		knotEnt, ok = tx.EntityByUniqueID(knotID)
		if !ok {
			t.Fatal("missing knot 2")
		}
		if !knotEnt.(*leashKnot).Interact(tx, nil, nil) {
			t.Fatal("leashKnot.Interact returned false")
		}
		if cow4.HolderLeashID() != 0 || !knotEnt.H().Closed() {
			t.Fatal("leashKnot.Interact did not release mob and close knot")
		}
		if got := countDroppedLeads(tx); got != 5 {
			t.Fatalf("lead drops after knot Interact = %d, want 5", got)
		}
	})
}
