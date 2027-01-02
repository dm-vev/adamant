package entity

import (
	"testing"
	"unsafe"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestOceanAquaticDeunionSizes(t *testing.T) {
	// Inline sizes of oceanBehaviour and aquaticMobBehaviour before the split
	// on linux/amd64. The spawn benchmarks also account for heap allocations.
	const ocean, aquatic = 3616, 2984
	for _, tc := range []struct {
		name           string
		size, baseline uintptr
	}{
		{"Drowned", unsafe.Sizeof(drownedBehaviour{}), ocean},
		{"Guardian", unsafe.Sizeof(guardianBehaviour{}), ocean},
		{"Nautilus", unsafe.Sizeof(nautilusBehaviour{}), ocean},
		{"Axolotl", unsafe.Sizeof(axolotlBehaviour{}), aquatic},
		{"Tadpole", unsafe.Sizeof(tadpoleBehaviour{}), aquatic},
		{"Cod", unsafe.Sizeof(codBehaviour{}), aquatic},
		{"Salmon", unsafe.Sizeof(salmonBehaviour{}), aquatic},
		{"TropicalFish", unsafe.Sizeof(tropicalFishBehaviour{}), aquatic},
		{"Pufferfish", unsafe.Sizeof(pufferfishBehaviour{}), aquatic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.size >= tc.baseline {
				t.Errorf("inline size %d bytes, want less than %d", tc.size, tc.baseline)
			}
		})
	}
}

func TestOceanAquaticDeunionDrownedBridge(t *testing.T) {
	var data world.EntityData
	oceanConfig{kind: oceanDrowned, baby: true}.Apply(&data)
	if _, ok := data.Data.(*drownedBehaviour); !ok {
		t.Fatalf("conversion created %T, want *drownedBehaviour", data.Data)
	}
	mob := entityDrownedType.Open(nil, nil, &data).(*Drowned)
	adultSpeed := .23
	if !mob.Baby() || mob.MaxHealth() != 20 || mob.Speed() != adultSpeed*1.5 {
		t.Fatalf("converted drowned has baby=%t max health=%g speed=%g", mob.Baby(), mob.MaxHealth(), mob.Speed())
	}
}

// reloadOceanAquatic writes the live state and decodes it into a fresh actor.
func reloadOceanAquatic(typ world.EntityType, data *world.EntityData) *world.EntityData {
	saved := typ.EncodeNBT(data)
	reloaded := &world.EntityData{NativeNBT: cloneNativeMobNBT(saved)}
	typ.DecodeNBT(saved, reloaded)
	return reloaded
}

func TestOceanAquaticDeunionNBT(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	for _, equipped := range []bool{false, true} {
		name := "Drowned"
		if equipped {
			name = "DrownedWithEquipment"
		}
		t.Run(name, func(t *testing.T) {
			var data world.EntityData
			entityDrownedType.DecodeNBT(map[string]any{
				"Health": float32(12), "IsBaby": byte(1), "CanPickUpLoot": byte(1),
			}, &data)
			before := data.Data.(*drownedBehaviour)
			if before.gear != nil {
				t.Fatal("empty drowned allocated equipment slots")
			}
			if equipped {
				before.setStack(slotMainhand, item.NewStack(item.Trident{}, 1))
				before.setStack(slotOffhand, item.NewStack(item.NautilusShell{}, 1))
				before.setDropChance(slotMainhand, 2)
			}
			reloaded := reloadOceanAquatic(entityDrownedType, &data)
			mob := entityDrownedType.Open(nil, nil, reloaded).(*Drowned)
			after := mob.b()
			if mob.Health() != 12 || !mob.Baby() || !after.canPickUpLoot() || mob.Speed() != before.speed {
				t.Fatalf("drowned health=%g baby=%t pickup=%t speed=%g", mob.Health(), mob.Baby(), after.canPickUpLoot(), mob.Speed())
			}
			main, off := mob.HeldItems()
			if !equipped {
				if after.gear != nil || !main.Empty() || !off.Empty() {
					t.Fatal("empty equipment did not stay empty and unallocated on reload")
				}
				return
			}
			_, trident := main.Item().(item.Trident)
			_, shell := off.Item().(item.NautilusShell)
			if !trident || !shell || after.dropChance(slotMainhand) != 2 {
				t.Fatalf("reloaded main=%T off=%T drop chance=%g", main.Item(), off.Item(), after.dropChance(slotMainhand))
			}
		})
	}
	for _, tc := range []struct {
		name             string
		typ              world.EntityType
		elder            bool
		maxHealth, speed float64
	}{
		{"Guardian", entityGuardianType, false, 30, .5},
		{"ElderGuardian", entityElderGuardianType, true, 80, .3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data world.EntityData
			tc.typ.DecodeNBT(map[string]any{"Health": float32(17), "Air": int16(123)}, &data)
			b := reloadOceanAquatic(tc.typ, &data).Data.(*guardianBehaviour)
			if b.elder != tc.elder || b.health.Health() != 17 || b.health.MaxHealth() != tc.maxHealth || b.speed != tc.speed || b.air != 123 || b.gear != nil {
				t.Fatalf("elder=%t health=%g/%g speed=%g air=%d equipment allocated=%t", b.elder, b.health.Health(), b.health.MaxHealth(), b.speed, b.air, b.gear != nil)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		typ    world.EntityType
		zombie bool
	}{
		{"Nautilus", entityNautilusType, false},
		{"ZombieNautilus", entityZombieNautilusType, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data world.EntityData
			tc.typ.DecodeNBT(map[string]any{"Tame": byte(1), "Age": int32(37)}, &data)
			before := data.Data.(*nautilusBehaviour)
			before.saddle = true
			before.bodyArmorMaterial = int(item.NautilusArmorIron)
			before.warm = tc.zombie
			b := reloadOceanAquatic(tc.typ, &data).Data.(*nautilusBehaviour)
			if b.zombie != tc.zombie || b.warm != tc.zombie || b.age != 37 || !b.tamed || !b.saddle || b.bodyArmorMaterial != int(item.NautilusArmorIron) {
				t.Fatalf("zombie=%t warm=%t age=%d tamed=%t saddle=%t armour=%d", b.zombie, b.warm, b.age, b.tamed, b.saddle, b.bodyArmorMaterial)
			}
		})
	}
	t.Run("Axolotl", func(t *testing.T) {
		var data world.EntityData
		axolotlType.DecodeNBT(map[string]any{"id": "minecraft:axolotl", "Variant": int32(3)}, &data)
		// Playing dead is transient AI state. Only the variant should survive.
		data.Data.(*axolotlBehaviour).playingDead = true
		before := axolotlType.Open(nil, nil, &data).(*Axolotl)
		after := axolotlType.Open(nil, nil, reloadOceanAquatic(axolotlType, &data)).(*Axolotl)
		if !before.PlayingDead() || after.PlayingDead() || after.Variant() != 3 {
			t.Fatalf("playing dead before=%t after=%t, variant=%d", before.PlayingDead(), after.PlayingDead(), after.Variant())
		}
	})
	t.Run("Tadpole", func(t *testing.T) {
		var data world.EntityData
		tadpoleType.DecodeNBT(map[string]any{"Age": int32(8321), "AgeLocked": byte(1)}, &data)
		b := reloadOceanAquatic(tadpoleType, &data).Data.(*tadpoleBehaviour)
		if b.age != 8321 || !b.ageLocked {
			t.Fatalf("age=%d locked=%t", b.age, b.ageLocked)
		}
	})
	t.Run("TropicalFish", func(t *testing.T) {
		const packed int32 = 1 | 2<<8 | 14<<16 | 7<<24
		var data world.EntityData
		tropicalFishType.DecodeNBT(map[string]any{"id": "minecraft:tropical_fish", "Variant": packed}, &data)
		after := tropicalFishType.Open(nil, nil, reloadOceanAquatic(tropicalFishType, &data)).(*TropicalFish)
		v, mark, color, color2 := after.BedrockVariant()
		if after.Variant() != packed || v != 1 || mark != 2 || color != 14 || color2 != 7 {
			t.Fatalf("packed=%#x Bedrock fields=(%d, %d, %d, %d)", after.Variant(), v, mark, color, color2)
		}
	})
}

func BenchmarkOceanAquaticSpawn(b *testing.B) {
	for _, tc := range []struct {
		name  string
		spawn func(world.EntitySpawnOpts) *world.EntityHandle
	}{
		{"Drowned", NewDrowned},
		{"Guardian", NewGuardian},
		{"Nautilus", NewNautilus},
		{"Axolotl", NewAxolotl},
		{"Tadpole", NewTadpole},
		{"TropicalFish", NewTropicalFish},
	} {
		b.Run(tc.name, func(b *testing.B) {
			// Measure constructor and handle allocation without world ticks.
			opts := world.EntitySpawnOpts{}
			b.ReportAllocs()
			for b.Loop() {
				tc.spawn(opts)
			}
		})
	}
}
