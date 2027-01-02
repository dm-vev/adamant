package entity

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Keep the actor stationary and its chunk loaded. The behaviour supplies a
// portal computer but does no AI, so each operation measures the same tick.
func BenchmarkCoreEntTick(b *testing.B) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer func() { _ = w.Close() }()
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		e := tx.AddEntity(opts.New(testMovingEntType{}, testMoveConfig{})).(*Ent)
		for tick := range int64(32) {
			e.Tick(tx, tick)
		}
		start := e.Age()
		tick := int64(32)
		b.ReportAllocs()
		for b.Loop() {
			e.Tick(tx, tick)
			tick++
		}
		if e.Age()-start != time.Duration(b.N)*(time.Second/20) {
			b.Error("tick did not advance the entity exactly once")
		}
	})
}

func BenchmarkCoreNBT(b *testing.B) {
	var attrs []nativeMobAttr
	for i, name := range []string{"health", "movement", "follow_range", "attack_damage", "knockback_resistance", "armor"} {
		value := float64(i + 10)
		attrs = append(attrs, nativeMobAttr{Name: "minecraft:" + name, Base: value, Current: value, DefaultMax: 1024, Max: 1024})
	}
	attrs[0].Raw = map[string]any{"Extension": map[string]any{"Version": int32(1)}}
	update := []nativeMobAttr{{Name: "minecraft:health", Base: 10, Current: 7, Max: 1024, DefaultMax: 1024}}
	retained := map[string]any{
		"Attributes": encodeNativeMobAttributes(nil, attrs),
		"UniqueID":   int64(1234), "Persistent": byte(1),
		"adamant:state": map[string]any{
			"Age": int32(-300), "Tags": []any{"a", "b"}, "SpawnReason": "structure",
			"Passengers": []any{map[string]any{"id": "minecraft:chicken"}},
		},
	}
	existing := readNativeMobAttributes(retained)
	patch := map[string]any{"Attributes": encodeNativeMobAttributes(existing, update)}
	source := map[string]any{
		"id": "minecraft:cow", "Health": float32(7), "Age": int32(-300),
		"Tags": []any{"a", "b"}, "PersistenceRequired": byte(1),
		"attributes": []any{map[string]any{"id": "minecraft:max_health", "base": float64(10)}},
	}
	var data world.EntityData
	CowType.DecodeNBT(retained, &data)
	data.NativeNBT = retained

	b.Run("ReadAttributes", func(b *testing.B) {
		for b.Loop() {
			readNativeMobAttributes(retained)
		}
	})
	b.Run("LookupAttribute", func(b *testing.B) {
		for b.Loop() {
			nativeMobAttribute(retained, "minecraft:health")
		}
	})
	b.Run("EncodeAttributes", func(b *testing.B) {
		for b.Loop() {
			encodeNativeMobAttributes(existing, update)
		}
	})
	b.Run("Merge", func(b *testing.B) {
		for b.Loop() {
			mergeNativeMobNBT(retained, patch)
		}
	})
	b.Run("ReadExtraState", func(b *testing.B) {
		for b.Loop() {
			readNativeMobExtraState(retained)
		}
	})
	b.Run("EncodeCow", func(b *testing.B) {
		for b.Loop() {
			CowType.EncodeNBT(&data)
		}
	})
	b.Run("DecodeCow", func(b *testing.B) {
		for b.Loop() {
			var d world.EntityData
			CowType.DecodeNBT(retained, &d)
		}
	})
	b.Run("FromStructure", func(b *testing.B) {
		for b.Loop() {
			if _, err := NewFromStructureNBT(source, world.EntitySpawnOpts{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
