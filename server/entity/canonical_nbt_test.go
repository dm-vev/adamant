package entity

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestCoreCanonicalBinaryNBT(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer func() { _ = w.Close() }()
	opts := world.EntitySpawnOpts{Position: mgl64.Vec3{12, 60, 2}}
	input := binaryNBT(t, map[string]any{
		"id": "minecraft:cow", "CustomName": "Daisy", "CustomNameVisible": int16(0),
		"Tags": []string{"first", "second"}, "Fire": int32(41),
		"FallDistance": float32(2.25), "OnGround": int64(1), "PersistenceRequired": int16(1),
		"Passengers":    []any{map[string]any{"id": "minecraft:chicken", "Tags": []string{"rider"}}},
		"adamant:state": map[string]any{"Age": int32(-17), "Future": int64(1 << 42)},
	})
	before := world.CloneNativeEntityNBT(input)
	h, err := NewFromStructureNBT(input, opts)
	if err != nil {
		t.Fatal(err)
	}
	cow := h.WorldlessEntity(nil).(*Cow)
	if !reflect.DeepEqual(before, input) {
		t.Fatal("structure decode changed the input")
	}
	if cow.NameTag() != "Daisy" || cow.AlwaysShowNameTag() || !cow.PersistenceRequired() {
		t.Errorf("name=%q visible=%t persistent=%t", cow.NameTag(), cow.AlwaysShowNameTag(), cow.PersistenceRequired())
	}
	if cow.Position() != opts.Position || cow.OnFireDuration() != 2050*time.Millisecond || !cow.OnGround() || cow.data.FallDistance != 2.25 {
		t.Errorf("position=%v fire=%v grounded=%t fall=%g", cow.Position(), cow.OnFireDuration(), cow.OnGround(), cow.data.FallDistance)
	}
	if cow.behaviour().ageTicks != -17 || !slices.Equal(cow.CommandTags(), []string{"first", "second"}) {
		t.Errorf("age=%d tags=%v", cow.behaviour().ageTicks, cow.CommandTags())
	}
	// Neither side of a binary save should be able to edit the retained state.
	retained := world.CloneNativeEntityNBT(cow.data.NativeNBT)
	input["Passengers"].([]any)[0].(map[string]any)["id"] = "changed"
	first := w.EntityNBT(h)
	saved := binaryNBT(t, first)
	state := readNativeMobExtraState(saved)
	if state["FallDistance"] != float32(2.25) || state["OnGround"] != int64(1) {
		t.Errorf("saved fall=%v ground=%v", state["FallDistance"], state["OnGround"])
	}
	if state["Future"] != int64(1<<42) || state["adamant:state"] != nil || !reflect.DeepEqual(state["Passengers"], before["Passengers"]) {
		t.Errorf("lost or nested passenger or extension data: %#v", state)
	}
	if saved["Fire"] != int16(41) || saved["CustomName"] != "Daisy" || saved["CustomNameVisible"] != byte(0) || saved["Persistent"] != byte(1) {
		t.Errorf("saved fire=%v name=%v visible=%v persistent=%v", saved["Fire"], saved["CustomName"], saved["CustomNameVisible"], saved["Persistent"])
	}
	first["adamant:state"].(map[string]any)["Passengers"].([]any)[0].(map[string]any)["id"] = "edited"
	if !reflect.DeepEqual(retained, cow.data.NativeNBT) || !reflect.DeepEqual(saved, binaryNBT(t, w.EntityNBT(h))) {
		t.Error("encoding changed or shared retained NBT")
	}
	// The species codec and the registry's shared decoder also run on world reload.
	d := world.EntityData{NativeNBT: world.CloneNativeEntityNBT(saved)}
	CowType.DecodeNBT(saved, &d)
	decodeSharedNBT(&d, saved)
	reloaded := Open(nil, nil, &d)
	if !reloaded.PersistenceRequired() || !slices.Equal(reloaded.CommandTags(), cow.CommandTags()) {
		t.Error("native reload lost persistence or command tags")
	}
}

func TestCoreCanonicalPersistenceAndAir(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer func() { _ = w.Close() }()
	for _, tc := range []struct {
		name     string
		airSet   bool
		savedAir int16
	}{
		{"absent", false, maxMobAirSupply},
		{"explicit zero", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := map[string]any{
				"id": "minecraft:cow", "PersistenceRequired": byte(1), "NoAI": byte(1),
			}
			if tc.airSet {
				source["Air"] = int16(0)
			}
			h, err := NewFromStructureNBT(binaryNBT(t, source), world.EntitySpawnOpts{})
			if err != nil {
				t.Fatal(err)
			}
			cow := h.WorldlessEntity(nil).(*Cow)
			ai := cow.MobAI()
			if !cow.PersistenceRequired() || !ai.NoAI {
				t.Errorf("persistent=%t NoAI=%t, want both true", cow.PersistenceRequired(), ai.NoAI)
			}
			if ai.airSet != tc.airSet || (ai.airSet && ai.air != 0) {
				t.Errorf("air=%d airSet=%t, want airSet=%t and zero if set", ai.air, ai.airSet, tc.airSet)
			}
			saved := binaryNBT(t, w.EntityNBT(h))
			if saved["Persistent"] != byte(1) || saved["NoAI"] != byte(1) || saved["Air"] != tc.savedAir {
				t.Errorf("saved Persistent=%v NoAI=%v Air=%v, want 1, 1, %d", saved["Persistent"], saved["NoAI"], saved["Air"], tc.savedAir)
			}
		})
	}
}

func TestCoreCanonicalStateOverrides(t *testing.T) {
	for _, key := range []string{"adamant:state", "adamant:java"} {
		source := binaryNBT(t, map[string]any{
			"id": "minecraft:cow", "CustomName": "ignored", "Fire": int16(99), "OnGround": byte(1),
			"Tags": []string{"stale"}, "PersistenceRequired": byte(1), "FallDistance": float64(3.75),
			key: map[string]any{"Fire": int64(0), "OnGround": byte(0), "Tags": []string{}, "PersistenceRequired": byte(0)},
		})
		h, err := NewFromStructureNBT(source, world.EntitySpawnOpts{NameTag: "override"})
		if err != nil {
			t.Fatal(err)
		}
		c := h.WorldlessEntity(nil).(*Cow)
		if c.NameTag() != "override" || c.OnFireDuration() != 0 || c.OnGround() || len(c.CommandTags()) != 0 || c.PersistenceRequired() || c.data.FallDistance != 3.75 {
			t.Errorf("%s: explicit zero or fallback lost: name=%q fire=%s ground=%t tags=%v persistent=%t distance=%g", key, c.NameTag(), c.OnFireDuration(), c.OnGround(), c.CommandTags(), c.PersistenceRequired(), c.data.FallDistance)
		}
	}
}

func TestCoreCanonicalNumbers(t *testing.T) {
	for _, tc := range []struct {
		fire, distance any
		ticks          int
		fall           float64
	}{
		{byte(3), int16(7), 3, 7},
		{int16(-1), math.NaN(), 0, 0},
		{int32(65537), float32(math.Inf(-1)), math.MaxInt16, 0},
		{int64(math.MaxInt64), math.Inf(1), math.MaxInt16, 0},
	} {
		source := binaryNBT(t, map[string]any{"Fire": tc.fire, "FallDistance": tc.distance, "Tags": []string{"unprojected"}})
		var d world.EntityData
		canonicalNBTConfig{typeOf: testMovingEntType{}, data: source}.Apply(&d)
		if d.FireDuration != time.Duration(tc.ticks)*time.Second/20 || d.FallDistance != tc.fall {
			t.Errorf("Fire=%v FallDistance=%v decoded as %v, %g", tc.fire, tc.distance, d.FireDuration, d.FallDistance)
		}
		if !slices.Equal(Open(nil, nil, &d).CommandTags(), []string{"unprojected"}) {
			t.Error("lost root Tags without a projected actor")
		}
	}
}

func TestCoreCanonicalConfigOwnership(t *testing.T) {
	native := map[string]any{"adamant:java": map[string]any{"old": byte(1)}, "Attributes": []any{map[string]any{"Name": "speed"}}}
	source := map[string]any{"Tags": []string{"first"}, "Signed": int8(-1)}
	cfg := canonicalNBTConfig{typeOf: testMovingEntType{}, data: source, native: native}
	var a, b world.EntityData
	cfg.Apply(&a)
	cfg.Apply(&b)
	a.NativeNBT["Attributes"].([]any)[0].(map[string]any)["Name"] = "changed"
	a.NativeNBT["adamant:state"].(map[string]any)["Tags"].([]string)[0] = "changed"
	if native["adamant:java"] == nil || native["adamant:state"] != nil || native["Attributes"].([]any)[0].(map[string]any)["Name"] != "speed" {
		t.Error("Apply modified the supplied native map")
	}
	if source["Tags"].([]string)[0] != "first" || b.NativeNBT["Attributes"].([]any)[0].(map[string]any)["Name"] != "speed" || readNativeMobExtraState(b.NativeNBT)["Tags"].([]string)[0] != "first" {
		t.Error("Apply shared mutable data between entities")
	}
	if readNativeMobExtraState(binaryNBT(t, b.NativeNBT))["Signed"] != byte(255) {
		t.Error("canonical signed byte lost its bits")
	}
}
