package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

// Check the partial input first, then decode both the in-memory save and
// the binary save into fresh data. Binary NBT represents booleans as bytes.
func checkAnimalNBT(t *testing.T, typ world.EntityType, input map[string]any, check func(*testing.T, any)) {
	t.Helper()
	var initial world.EntityData
	typ.DecodeNBT(input, &initial)
	check(t, initial.Data)
	saved := typ.EncodeNBT(&initial)
	for _, n := range []map[string]any{saved, speciesWireNBT(t, saved)} {
		var restored world.EntityData
		typ.DecodeNBT(n, &restored)
		check(t, restored.Data)
	}
}

func TestAnimalPartialNBT(t *testing.T) {
	id := uuid.UUID{0: 0x93, 7: 3, 15: 5}
	t.Run("Cat", func(t *testing.T) {
		checkAnimalNBT(t, entityCatType, map[string]any{
			"Owner": [4]int32(uuidIntArray(id.String())), "Sitting": byte(1), "Age": int32(-300),
			"variant": "minecraft:calico", "AgeLocked": true, "CollarColor": byte(14),
			"adamant:state": map[string]any{"Sitting": false, "CollarColor": byte(0)},
		}, func(t *testing.T, data any) {
			c := data.(*catBehaviour)
			if !c.tamed || c.ownerUUID != id.String() || c.orderedToSit || c.collarColor != 0 || c.variant != 5 {
				t.Errorf("cat tame=%t owner=%q sitting=%t collar=%d variant=%d", c.tamed, c.ownerUUID, c.orderedToSit, c.collarColor, c.variant)
			}
			if c.ageTicks != -300 || !c.breeding.ageLocked {
				t.Errorf("cat age=%d locked=%t", c.ageTicks, c.breeding.ageLocked)
			}
		})
	})
	t.Run("Panda", func(t *testing.T) {
		checkAnimalNBT(t, entityPandaType, map[string]any{
			"Variant": int32(pandaLazy), "MainGene": int32(pandaLazy), "HiddenGene": int32(pandaBrown),
			"Rolling": true, "Sitting": byte(1), "UnhappyTicks": int32(13),
			"adamant:state": map[string]any{"Sitting": byte(0), "LyingOnBack": true, "UnhappyTicks": int32(0)},
		}, func(t *testing.T, data any) {
			s := data.(*pandaState)
			if s.variant != pandaLazy || s.gene != pandaLazy || s.hiddenGene != pandaBrown || s.unhappy != 0 {
				t.Errorf("panda variant=%d genes=%d/%d unhappy=%d", s.variant, s.gene, s.hiddenGene, s.unhappy)
			}
			if !s.rolling || s.sitting || !s.lying {
				t.Errorf("panda rolling=%t sitting=%t lying=%t", s.rolling, s.sitting, s.lying)
			}
		})
	})
	t.Run("PandaSneeze", func(t *testing.T) {
		checkAnimalNBT(t, entityPandaType, map[string]any{
			"Age": int32(-250), "SneezeTicks": int32(5), "adamant:state": map[string]any{"NoAI": byte(0)},
		}, func(t *testing.T, data any) {
			p := data.(*pandaState)
			if !p.sneezing || p.sneezeCounter != 5 {
				t.Errorf("panda sneezing=%t counter=%d", p.sneezing, p.sneezeCounter)
			}
		})
	})
	t.Run("Parrot", func(t *testing.T) {
		checkAnimalNBT(t, entityParrotType, map[string]any{
			"Variant": int32(3), "Tame": true, "Health": float32(7),
			"adamant:java": map[string]any{"Sitting": true, "MaxHealth": float32(9)},
		}, func(t *testing.T, data any) {
			p := data.(*parrotBehaviour)
			if !p.tamed || !p.orderedToSit || p.variant != 3 || p.health.Health() != 7 || p.health.MaxHealth() != 9 {
				t.Errorf("parrot tame=%t sitting=%t variant=%d health=%g/%g", p.tamed, p.orderedToSit, p.variant, p.health.Health(), p.health.MaxHealth())
			}
		})
	})
	t.Run("Rabbit", func(t *testing.T) {
		checkAnimalNBT(t, entityRabbitType, map[string]any{
			"RabbitType": int32(99), "MoreCarrotTicks": int32(17), "Age": int32(20),
			"InLove": int32(123), "LoveCause": uuidIntArray(id.String()), "ForcedAge": int32(100),
			"AgeLocked": byte(1), "adamant:state": map[string]any{"Age": int32(0), "AgeLocked": false},
		}, func(t *testing.T, data any) {
			r := data.(*rabbitBehaviour)
			if !r.killer || r.variant != 99 || r.moreCarrotTicks != 17 || r.age != 0 {
				t.Errorf("rabbit killer=%t variant=%d carrot ticks=%d age=%d", r.killer, r.variant, r.moreCarrotTicks, r.age)
			}
			b := r.breeding
			if b.inLove != 123 || b.loveCause != id || b.forcedAge != 100 || b.ageLocked {
				t.Errorf("rabbit love=%d cause=%v forced age=%d locked=%t", b.inLove, b.loveCause, b.forcedAge, b.ageLocked)
			}
		})
	})
}

func TestAnimalNBTHealth(t *testing.T) {
	for _, typ := range []world.EntityType{entityCatType, entityPandaType, entityRabbitType, entityParrotType} {
		t.Run(typ.EncodeEntity(), func(t *testing.T) {
			check := func(n map[string]any, want float64) {
				checkAnimalNBT(t, typ, n, func(t *testing.T, data any) {
					e := typ.Open(nil, nil, &world.EntityData{Data: data}).(Living)
					if e.Health() != want || e.MaxHealth() != 8 {
						t.Errorf("health=%g/%g, want %g/8", e.Health(), e.MaxHealth(), want)
					}
				})
			}
			attr := map[string]any{"Name": "minecraft:health", "Base": float32(8)}
			check(map[string]any{"Attributes": []any{attr}}, 8)
			check(map[string]any{"Attributes": []any{attr}, "Health": float32(3)}, 3)
			attr["Current"] = float32(0)
			check(map[string]any{"Attributes": []any{attr}}, 0)
		})
	}
}

func TestAnimalRetainedNBT(t *testing.T) {
	// A legacy field retained in NativeNBT must not supersede the current
	// value in the format the species writes.
	for _, tc := range []struct {
		typ    world.EntityType
		conf   world.EntityConfig
		legacy map[string]any
	}{
		{entityCatType, catBehaviourConfig{Variant: 3, variantSet: true}, map[string]any{"CatType": int32(1)}},
		{entityParrotType, parrotConfig{Variant: 3}, map[string]any{"Variant": int32(1)}},
	} {
		d := world.EntityData{NativeNBT: map[string]any{"adamant:state": tc.legacy}}
		tc.conf.Apply(&d)
		saved := speciesWireNBT(t, tc.typ.EncodeNBT(&d))
		var restored world.EntityData
		tc.typ.DecodeNBT(saved, &restored)
		if got := tc.typ.Open(nil, nil, &restored).(interface{ Variant() int }).Variant(); got != 3 {
			t.Errorf("%s restored variant %d, want 3", tc.typ.EncodeEntity(), got)
		}
	}
}
