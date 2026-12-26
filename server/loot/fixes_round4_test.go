package loot

import (
	"testing"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
)

type round4PlayerArmourEntity struct {
	world.Entity
	arm *inventory.Armour
}

func (e round4PlayerArmourEntity) Armour() *inventory.Armour { return e.arm }

type round4MobArmourEntity struct {
	world.Entity
	head, chest, legs, feet item.Stack
}

func (e round4MobArmourEntity) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	return e.head, e.chest, e.legs, e.feet
}

func TestFixesRound4EquipmentStackArmour(t *testing.T) {
	arm := inventory.NewArmour(nil)
	helm := item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1)
	arm.SetHelmet(helm)

	got, err := equipmentStack(round4PlayerArmourEntity{arm: arm}, "head")
	if err != nil || !got.Equal(helm) {
		t.Fatalf("Armour() head = %#v, err=%v, want diamond helmet", got, err)
	}

	boots := item.NewStack(item.Boots{Tier: item.ArmourTierIron{}}, 1)
	got, err = equipmentStack(round4MobArmourEntity{feet: boots}, "feet")
	if err != nil || !got.Equal(boots) {
		t.Fatalf("EquipmentArmour() feet = %#v, err=%v, want iron boots", got, err)
	}
}

func TestFixesRound4SequenceKeepsPrecedingEntries(t *testing.T) {
	r := vanilla.NewLegacyRandom(1)
	c := &Context{Random: &r}

	seq := entry{
		Type: "minecraft:sequence",
		Children: []entry{
			{Type: "minecraft:item", Name: "minecraft:diamond", Weight: 1},
			{Type: "minecraft:empty", Weight: 1},
			{Type: "minecraft:item", Name: "minecraft:emerald", Weight: 1},
		},
	}
	got, err := expand(seq, c)
	if err != nil {
		t.Fatalf("expand sequence failed: %v", err)
	}
	if len(got) != 1 || got[0].Name != "minecraft:diamond" {
		t.Fatalf("sequence returned %#v, want [minecraft:diamond]", got)
	}
}
