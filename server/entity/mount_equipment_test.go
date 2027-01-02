package entity

import (
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestMountDropEquipmentClearsAndKeepsSlice(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		dm := tx.AddEntity(NewDonkey(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*donkey)
		b := dm.Behaviour().(*equineBehaviour)
		b.tamed, b.saddled = true, true
		b.armor = item.NewStack(item.IronHorseArmour{}, 1)
		gear := dm.gearInventory()
		if !dm.attachChest(tx) {
			t.Fatal("failed to attach chest to donkey")
		}
		inv := dm.Inventory()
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
	mt := donkeyType
	cfg := defaultMountConfig(mountDonkey)
	cfg.Chested = true
	cfg.Apply(d)
	b := d.Data.(*equineBehaviour)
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
	chest := decoded.Data.(*equineBehaviour).chestItems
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
