package loot

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
)

type playerArmourEntity struct {
	world.Entity
	arm *inventory.Armour
}

func (e playerArmourEntity) Armour() *inventory.Armour { return e.arm }

type mobArmourEntity struct {
	world.Entity
	head, chest, legs, feet item.Stack
}

func (e mobArmourEntity) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	return e.head, e.chest, e.legs, e.feet
}

func TestEquipmentStackArmour(t *testing.T) {
	arm := inventory.NewArmour(nil)
	helm := item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1)
	arm.SetHelmet(helm)

	got, err := equipmentStack(playerArmourEntity{arm: arm}, "head")
	if err != nil || !got.Equal(helm) {
		t.Fatalf("Armour() head = %#v, err=%v, want diamond helmet", got, err)
	}

	boots := item.NewStack(item.Boots{Tier: item.ArmourTierIron{}}, 1)
	got, err = equipmentStack(mobArmourEntity{feet: boots}, "feet")
	if err != nil || !got.Equal(boots) {
		t.Fatalf("EquipmentArmour() feet = %#v, err=%v, want iron boots", got, err)
	}
}
