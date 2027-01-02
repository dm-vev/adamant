package entity

import (
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func roundTripCoreEffectsNBT(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	raw, err := nbt.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := nbt.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestCoreEffectsAndAttributesBinaryNBT(t *testing.T) {
	var before world.EntityData
	zombieType.Apply(&before)
	b := before.Data.(hostileBehaviour).base()
	want := []effect.Effect{
		effect.NewAmbient(effect.Resistance, 256, 70001*50*time.Millisecond),
		effect.NewInfinite(effect.FireResistance, 2).WithoutParticles(),
		effect.New(effect.WaterBreathing, 3, time.Minute).WithoutParticles(),
	}
	for _, e := range want {
		b.effects.Add(e, nil)
	}
	health := b.attrs.get("minecraft:max_health", 20)
	health.setModifier("test:bonus", 4, "add_value")
	health.setModifier("test:base", .25, "add_multiplied_base")
	health.setModifier("test:total", -.5, "add_multiplied_total")
	b.attrs.get("minecraft:movement_speed", .23)

	// Serialize the species and shared fields together as the world does.
	encoded := zombieType.EncodeNBT(&before)
	maps.Copy(encoded, encodeSharedNBT(&before))
	saved := roundTripCoreEffectsNBT(t, encoded)
	var after world.EntityData
	zombieType.DecodeNBT(saved, &after)
	decodeSharedNBT(&after, saved)
	got := after.Data.(hostileBehaviour).base()
	if effects := got.effects.Effects(); !slices.Equal(effects, want) {
		t.Errorf("restored effects = %+v, want %+v", effects, want)
	}
	if !reflect.DeepEqual(got.attrs, b.attrs) || got.health.MaxHealth() != 15 {
		t.Errorf("restored attributes = %+v, max health = %v, want %+v and 15", got.attrs.encode(), got.health.MaxHealth(), b.attrs.encode())
	}
}

func TestCoreEffectsAndAttributesNBTTypes(t *testing.T) {
	// A typed list of compounds becomes []any after decoding into a map.
	// Boolean flags become bytes, but integer tags retain their widths.
	source := map[string]any{
		"ActiveEffects": []map[string]any{
			{"Id": int32(11), "Amplifier": int16(2), "Duration": int64(70001), "Ambient": true, "ShowParticles": false},
			{"Id": byte(12), "Duration": int16(-1), "ShowParticles": true},
			{"Id": byte(13), "Duration": int32(20), "Ambient": byte(2), "ShowParticles": byte(2)},
			{"Id": byte(16), "Duration": int32(40), "Ambient": int16(1)},
		},
		"attributes": []map[string]any{
			{"id": "minecraft:max_health", "base": int16(20), "modifiers": []map[string]any{
				{"id": "test:bonus", "amount": byte(4), "operation": "add_value"},
			}},
		},
	}
	want := []effect.Effect{
		effect.NewAmbient(effect.Resistance, 3, 70001*50*time.Millisecond).WithoutParticles(),
		effect.NewInfinite(effect.FireResistance, 1),
		effect.New(effect.WaterBreathing, 1, time.Second).WithoutParticles(),
		effect.NewAmbient(effect.NightVision, 1, 2*time.Second),
	}
	for _, tc := range []struct {
		name string
		data map[string]any
	}{
		{"Binary", roundTripCoreEffectsNBT(t, source)},
		{"Typed", source},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data world.EntityData
			canonicalNBTConfig{typeOf: zombieType, data: tc.data}.Apply(&data)
			decodeMobEffects(&data, tc.data)
			b := data.Data.(hostileBehaviour).base()
			if got := b.effects.Effects(); !slices.Equal(got, want) {
				t.Errorf("restored effects = %+v, want %+v", got, want)
			}
			if got := b.health.MaxHealth(); got != 24 {
				t.Errorf("max health = %v, want 24", got)
			}
		})
	}
}

func TestEffectEntryRejectsOverflow(t *testing.T) {
	for _, entry := range []map[string]any{
		{"Id": int32(267)}, // Truncating to a byte would turn this into Resistance.
		{"Id": byte(11), "Amplifier": int16(256)},
		{"Id": byte(11), "Amplifier": int16(-1)},
		{"Id": byte(11), "Duration": int64(1 << 31)},
	} {
		if e, ok := decodeEffectEntry(entry); ok {
			t.Errorf("out-of-range entry %v decoded as %+v", entry, e)
		}
	}
}

// TestEveryMobPersistsItsEffects guards against mobs whose effects are lost
// on saving because their behaviour does not expose its effect manager.
func TestEveryMobPersistsItsEffects(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		for _, typ := range DefaultRegistry.Types() {
			h := spawnMob(typ.EncodeEntity(), world.EntitySpawnOpts{Position: mgl64.Vec3{0, 100, 0}, SpawnFinalized: true})
			if h == nil {
				continue
			}
			l, ok := tx.AddEntity(h).(Living)
			if !ok {
				continue
			}
			// Ender dragons ignore status effects.
			if l.AddEffect(effect.New(effect.Speed, 1, time.Second)); len(l.Effects()) == 0 {
				continue
			}
			b, ok := l.(interface{ Behaviour() Behaviour })
			if !ok {
				t.Errorf("%s keeps its effects outside a behaviour", typ.EncodeEntity())
				continue
			}
			if _, ok := b.Behaviour().(effectHolder); !ok {
				t.Errorf("%s does not persist its effects", typ.EncodeEntity())
			}
		}
	})
}
