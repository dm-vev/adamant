package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/dm-vev/adamant/net/nbt"
)

type stubOffhandUser struct {
	world.Entity
	main, off item.Stack
}

func (u *stubOffhandUser) HeldItems() (item.Stack, item.Stack) { return u.main, u.off }
func (u *stubOffhandUser) SetHeldItems(main, off item.Stack)   { u.main, u.off = main, off }
func (u *stubOffhandUser) UsingItem() bool                     { return false }
func (u *stubOffhandUser) ReleaseItem()                        {}
func (u *stubOffhandUser) UseItem()                            {}

func TestAllayAcceptItemIgnoresOffhandDupe(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		a := tx.AddEntity(NewAllay(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*allay)
		u := &stubOffhandUser{Entity: a, off: item.NewStack(item.Diamond{}, 1)}
		ctx := &item.UseContext{}
		if a.AcceptItem(u, tx, ctx) {
			t.Fatal("allay accepted offhand item when main hand was empty")
		}
		if held, _ := a.HeldItems(); !held.Empty() {
			t.Fatalf("allay should not hold a duped offhand item, got %v", held)
		}
		a.b().dancing = true
		u.off = item.NewStack(item.AmethystShard{}, 1)
		if a.AcceptItem(u, tx, ctx) {
			t.Fatal("dancing allay duplicated using offhand amethyst shard when main hand was empty")
		}
		if !a.CanDuplicate() {
			t.Fatal("allay duplication cooldown changed despite rejected offhand interaction")
		}
		// Retrieving an item with an empty main hand must still work.
		u.off = item.Stack{}
		a.setHeld(item.NewStack(item.Diamond{}, 1))
		ctx = &item.UseContext{}
		if !a.AcceptItem(u, tx, ctx) {
			t.Fatal("allay failed to return held item to empty main hand")
		}
		if held, _ := a.HeldItems(); !held.Empty() {
			t.Fatalf("allay still holds item after returning it: %v", held)
		}
		if !ctx.ReplaceHeldItem || ctx.NewItem.Empty() {
			t.Fatalf("expected retrieved item in UseContext, got %+v", ctx)
		}
	})
}

func TestMountDropEquipmentClearsAndKeepsSlice(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		dm := tx.AddEntity(NewDonkey(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*donkey)
		b := dm.b()
		b.tamed, b.saddled = true, true
		b.armor = item.NewStack(item.IronHorseArmour{}, 1)
		gear := dm.gearInventory()
		if !dm.attachChest(tx) {
			t.Fatal("failed to attach chest to donkey")
		}
		inv := b.chestInventory()
		if err := inv.SetItem(0, item.NewStack(item.Diamond{}, 3)); err != nil {
			t.Fatal(err)
		}
		dm.dropCustomDeathLoot(true, 0)
		dm.dropCustomDeathLoot(true, 0)
		if b.saddled || !b.armor.Empty() {
			t.Fatalf("expected gear cleared after drop, saddled=%v armor=%v", b.saddled, b.armor)
		}
		if !gear.Empty() {
			t.Fatal("expected gearInv cleared after drop")
		}
		dm.dropEquipment()
		dm.dropEquipment()
		if b.chested {
			t.Fatal("expected chested=false after dropEquipment")
		}
		if b.chestItems == nil {
			t.Fatal("dropEquipment must not nil b.chestItems while viewers may hold chestInv")
		}
		if !inv.Empty() {
			t.Fatal("expected chestInv cleared after dropEquipment")
		}
		if err := inv.SetItem(0, item.NewStack(item.Stick{}, 1)); err != nil {
			t.Fatalf("writing to cleared chestInv panicked or failed: %v", err)
		}
		items, chests := 0, 0
		for e := range tx.Entities() {
			if ie, ok := e.(*Ent); ok && ie.H().Type() == ItemType {
				s := ie.Behaviour().(*ItemBehaviour).Item()
				switch s.Item().(type) {
				case item.Diamond:
					items += s.Count()
				case block.Chest:
					chests += s.Count()
				}
			}
		}
		if items != 3 || chests != 1 {
			t.Fatalf("dropped diamonds=%d chests=%d, want 3 and 1", items, chests)
		}
	})
}

func TestMountNativeNBTPreservesDamagedAndNamedItems(t *testing.T) {
	t.Parallel()
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).Damage(250).WithCustomName("Blade")
	d := &world.EntityData{}
	mt := mountType{kind: mountDonkey, native: "donkey", width: 1.3965, height: 1.5}
	cfg := defaultMountConfig(mountDonkey)
	cfg.Chested = true
	cfg.Apply(d)
	b := d.Data.(*mountBehaviour)
	b.chestItems = make([]item.Stack, b.chestSize())
	b.chestItems[0] = sword

	encoded := mt.EncodeNBT(d)
	raw, err := nbt.Marshal(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var roundTripped map[string]any
	if err := nbt.Unmarshal(raw, &roundTripped); err != nil {
		t.Fatal(err)
	}
	decoded := &world.EntityData{}
	mt.DecodeNBT(roundTripped, decoded)
	chest := decoded.Data.(*mountBehaviour).chestItems
	if len(chest) == 0 {
		t.Fatal("decoded chestItems is empty")
	}
	got := chest[0]
	if got.Empty() {
		t.Fatal("damaged sword was deleted on mount NBT round-trip")
	}
	if got.Durability() != sword.Durability() {
		t.Fatalf("durability=%d, want %d", got.Durability(), sword.Durability())
	}
	if got.CustomName() != "Blade" {
		t.Fatalf("customName=%q, want %q", got.CustomName(), "Blade")
	}
}

func TestMinecartContainerDestroyNoDoubleDrop(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		cart := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(entityChestMinecartType, chestMinecartConf)).(*minecartContainer)
		if err := cart.Inventory().SetItem(0, item.NewStack(item.Diamond{}, 4)); err != nil {
			t.Fatal(err)
		}
		cart.Destroy(tx, ExplosionDamageSource{}, nil)
		cart.Destroy(tx, ExplosionDamageSource{}, nil)
		diamonds, carts := 0, 0
		for e := range tx.Entities() {
			if ie, ok := e.(*Ent); ok && ie.H().Type() == ItemType {
				s := ie.Behaviour().(*ItemBehaviour).Item()
				switch s.Item().(type) {
				case item.Diamond:
					diamonds += s.Count()
				case item.MinecartChest:
					carts += s.Count()
				}
			}
		}
		if diamonds != 4 || carts != 1 {
			t.Fatalf("diamonds=%d carts=%d, want 4 and 1", diamonds, carts)
		}
	})
}

func TestBreachScalesMobArmourReduction(t *testing.T) {
	t.Parallel()
	var gear mobGear
	gear.items[slotChest] = item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1)
	gear.items[slotLegs] = item.NewStack(item.Leggings{Tier: item.ArmourTierDiamond{}}, 1)
	normal := mobArmourAbsorb(&gear, 0, 20, AttackDamageSource{})
	breached := mobArmourAbsorb(&gear, 0, 20, MaceSmashDamageSource{ArmourMultiplier: 0.4})
	if !(breached > normal) {
		t.Fatalf("Breach should increase damage past mob armour: normal=%v breached=%v", normal, breached)
	}
	normalBody := damageAfterArmour(20, AttackDamageSource{}, 10, 0)
	breachedBody := damageAfterArmour(20, MaceSmashDamageSource{ArmourMultiplier: 0.4}, 10, 0)
	if math.Abs((20-breachedBody)-(20-normalBody)*0.4) > 1e-4 {
		t.Fatalf("damageAfterArmour Breach scaling wrong: normal=%v breached=%v", normalBody, breachedBody)
	}
}

func TestWardenIncreaseAngerUsesByUUIDBeforeEviction(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		a := newAngerManagement(nil)
		for range maxWardenSuspects {
			h := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).H()
			a.suspects = append(a.suspects, &angerSuspect{h: h, anger: 50})
		}
		candidate := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1.5, 65, 0.5}}))
		a.byUUID[candidate.H().UUID()] = 40
		got := a.increaseAnger(candidate, 20)
		if got != 60 {
			t.Fatalf("increaseAnger=%d, want 60 (40 from byUUID + 20 should evict 50)", got)
		}
		if len(a.suspects) != maxWardenSuspects {
			t.Fatalf("suspects len=%d, want %d", len(a.suspects), maxWardenSuspects)
		}
	})
}

func TestDeathRegistryPerWorldFIFO(t *testing.T) {
	t.Parallel()
	w1 := world.Config{Synchronous: true}.New()
	w2 := world.Config{Synchronous: true}.New()
	t.Cleanup(func() {
		_ = w1.Close()
		_ = w2.Close()
	})
	var id1, id2 = NewCow(world.EntitySpawnOpts{}).UUID(), NewCow(world.EntitySpawnOpts{}).UUID()
	mustDo(t, w1, func(tx *world.Tx) {
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}))
		id1 = cow.H().UUID()
		recordDeath(tx, cow)
		if _, ok := recentDeath(tx, id1); !ok {
			t.Fatal("expected recorded death in w1")
		}
	})
	mustDo(t, w2, func(tx *world.Tx) {
		if _, ok := recentDeath(tx, id1); ok {
			t.Fatal("death recorded in w1 leaked into w2")
		}
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}))
		id2 = cow.H().UUID()
		recordDeath(tx, cow)
		if _, ok := recentDeath(tx, id2); !ok {
			t.Fatal("expected recorded death in w2")
		}
	})
}
