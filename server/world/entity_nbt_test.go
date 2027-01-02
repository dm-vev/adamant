package world

import (
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/google/uuid"
)

func binaryEntityNBT(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	buf, err := nbt.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := nbt.Unmarshal(buf, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestEntityNBTBinaryRoundTrip(t *testing.T) {
	w := &World{}
	vehicle := NewEntity(testEntityType{}, testEntityConfig{})
	h := EntitySpawnOpts{
		ID:       uuid.MustParse("67491480-7a42-4168-980a-c6906b09f268"),
		Position: [3]float64{1.5, 64, -3.25}, Velocity: [3]float64{0.25, 0, -1.5},
		Rotation: [2]float64{90.5, -12}, NameTag: "Rider", SpawnReason: "test", Riding: vehicle,
	}.New(testEntityType{}, testEntityConfig{})
	h.data.OnGround, h.data.FallDistance = true, 2.5
	h.data.AlwaysShowNameTag = false
	h.data.FireDuration, h.data.Age = 350*time.Millisecond, 5*time.Second
	saved := w.EntityNBT(h)
	// MCDB writes the ID alongside the actor's payload.
	saved["UniqueID"] = h.UniqueID()
	for _, format := range []string{"default", "little endian"} {
		t.Run(format, func(t *testing.T) {
			var data map[string]any
			if format == "default" {
				data = binaryEntityNBT(t, saved)
			} else {
				buf, err := nbt.MarshalEncoding(saved, nbt.LittleEndian)
				if err != nil {
					t.Fatal(err)
				}
				if err := nbt.UnmarshalEncoding(buf, &data, nbt.LittleEndian); err != nil {
					t.Fatal(err)
				}
			}
			for key, want := range map[string]any{
				"OnGround": byte(1), "FallDistance": float32(2.5), "CustomNameVisible": byte(0),
				"NameTag": "Rider", "CustomName": "Rider", "Fire": int16(7), "Age": int16(100),
				"UniqueID": h.UniqueID(), "identifier": h.Type().EncodeEntity(),
			} {
				if got := data[key]; got != want {
					t.Errorf("%s = %T(%v), want %T(%v)", key, got, got, want, want)
				}
			}
			got := w.entityFromNBT(h.Type(), h.UniqueID(), data)
			if got == nil {
				t.Fatal("valid actor rejected")
			}
			if got.UUID() != h.UUID() || got.pendingVehicle != vehicle.UUID() || got.SpawnReason() != "test" {
				t.Errorf("UUID = %v, vehicle = %v, spawn reason = %q, state = %#v", got.UUID(), got.pendingVehicle, got.SpawnReason(), data["adamant:state"])
			}
			d := &got.data
			if d.Pos != h.data.Pos || d.Vel != h.data.Vel || d.Rot != h.data.Rot {
				t.Errorf("position = %v, velocity = %v, rotation = %v", d.Pos, d.Vel, d.Rot)
			}
			if !d.OnGround || d.FallDistance != 2.5 || d.Name != "Rider" || d.AlwaysShowNameTag {
				t.Errorf("OnGround = %v, FallDistance = %v, name = %q, always = %v", d.OnGround, d.FallDistance, d.Name, d.AlwaysShowNameTag)
			}
			if d.Age != h.data.Age || d.FireDuration != h.data.FireDuration {
				t.Errorf("age = %v, fire = %v", d.Age, d.FireDuration)
			}
		})
	}
}

func TestEntityNBTBinaryClear(t *testing.T) {
	h := entityFromData(testEntityType{}, 7, binaryEntityNBT(t, map[string]any{
		"NameTag": "old", "CustomName": "old", "CustomNameVisible": byte(1),
		"OnGround": byte(1), "FallDistance": float32(8), "Fire": int16(60),
		"adamant:java": map[string]any{"SpawnReason": "test", "extra": int32(4)},
	}))
	h.data.Name, h.data.SpawnReason = "", ""
	h.data.OnGround, h.data.FallDistance, h.data.FireDuration = false, 0, 0
	data := binaryEntityNBT(t, h.encodeNBT())
	if data["OnGround"] != byte(0) || data["FallDistance"] != float32(0) || data["Fire"] != int16(0) {
		t.Errorf("saved stale values: OnGround = %v, FallDistance = %v, Fire = %v", data["OnGround"], data["FallDistance"], data["Fire"])
	}
	got := entityFromData(testEntityType{}, 7, data)
	if got.data.Name != "" || got.SpawnReason() != "" || got.data.OnGround || got.data.FallDistance != 0 || got.data.FireDuration != 0 {
		t.Errorf("reloaded name = %q, reason = %q, ground = %v, fall = %v, fire = %v", got.data.Name, got.SpawnReason(), got.data.OnGround, got.data.FallDistance, got.data.FireDuration)
	}
	if data["adamant:state"].(map[string]any)["extra"] != int32(4) {
		t.Error("lost unrelated legacy entity state")
	}
}

func TestEntityNBTBinaryNumbers(t *testing.T) {
	for _, tc := range []struct{ zero, one any }{
		{byte(0), byte(1)}, {int16(0), int16(1)}, {int32(0), int32(1)}, {int64(0), int64(1)},
	} {
		h := entityFromData(testEntityType{}, 1, binaryEntityNBT(t, map[string]any{
			"Fire": tc.one, "Age": tc.one, "OnGround": tc.one, "FallDistance": tc.one,
			"CustomName": "test", "CustomNameVisible": tc.zero,
		}))
		if h.data.FireDuration != 50*time.Millisecond || h.data.Age != 50*time.Millisecond || !h.data.OnGround || h.data.FallDistance != 1 || h.data.AlwaysShowNameTag {
			t.Errorf("%T: fire = %v, age = %v, ground = %v, fall = %v, always = %v", tc.one, h.data.FireDuration, h.data.Age, h.data.OnGround, h.data.FallDistance, h.data.AlwaysShowNameTag)
		}
	}
	h := entityFromData(testEntityType{}, 1, binaryEntityNBT(t, map[string]any{
		"Pos": []float64{1.5, -2.5, 3.25}, "Motion": []float64{10, -1, 11}, "Rotation": []float64{90, -2},
		"FallDistance": float64(2.5), "Fire": int16(-1),
	}))
	if h.data.Pos != [3]float64{1.5, -2.5, 3.25} || h.data.Vel != [3]float64{10, -1, 0} || h.data.Rot != [2]float64{90, -2} || h.data.FallDistance != 2.5 || h.data.FireDuration != 0 {
		t.Errorf("pos = %v, motion = %v, rotation = %v, fall = %v, fire = %v", h.data.Pos, h.data.Vel, h.data.Rot, h.data.FallDistance, h.data.FireDuration)
	}
	for _, data := range []map[string]any{
		{"Pos": []float64{0, math.NaN(), 0}}, {"Rotation": []float64{math.Inf(1), 0}}, {"Pitch": math.NaN()},
	} {
		if entityFromData(testEntityType{}, 1, binaryEntityNBT(t, data)) != nil {
			t.Errorf("accepted invalid data %v", data)
		}
	}
}

func TestEntityNBTBinaryOwnership(t *testing.T) {
	input := binaryEntityNBT(t, map[string]any{
		"Tags": []string{"one", "two"}, "nested": []any{map[string]any{"ints": []int32{9, 8}}},
		"Pos": []float32{1, 2, 3},
	})
	h := entityFromData(testEntityType{}, 1, input)
	snapshot := h.encodeNBT()
	for _, data := range []map[string]any{input, snapshot} {
		data["Tags"].([]any)[0] = "changed"
		data["nested"].([]any)[0].(map[string]any)["ints"].([]int32)[0] = 1
	}
	got := binaryEntityNBT(t, h.encodeNBT())
	if got["Tags"].([]any)[0] != "one" || got["nested"].([]any)[0].(map[string]any)["ints"].([]int32)[0] != 9 {
		t.Errorf("native data aliased: tags = %v, nested = %v", got["Tags"], got["nested"])
	}
}

func TestEntityNBTSnapshotAllocations(t *testing.T) {
	// Start with retained lists from an actual reload, not a new handle.
	h := entityFromData(testEntityType{}, 1, binaryEntityNBT(t, NewEntity(testEntityType{}, testEntityConfig{}).encodeNBT()))
	h.w = &World{}
	tx := &Tx{w: h.w}
	encode := testing.AllocsPerRun(100, func() { _ = h.encodeNBT() })
	snapshot := testing.AllocsPerRun(100, func() { _ = h.NBT(tx) })
	merge := testing.AllocsPerRun(100, func() {
		if err := h.MergeNBT(tx, map[string]any{"Fire": int16(10)}); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("allocations per call: encode %g, snapshot %g, merge %g", encode, snapshot, merge)
	if snapshot > encode {
		t.Errorf("detached snapshot allocated %g more times than encoding", snapshot-encode)
	}
}

func TestEntityNBTBinaryMerge(t *testing.T) {
	w := Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *Tx) {
		h := tx.AddEntity(EntitySpawnOpts{NameTag: "Original", Rotation: [2]float64{34, 10}}.New(testEntityType{}, testEntityConfig{})).H()
		id := h.UUID()
		h.data.Pos[0], h.data.Vel[2], h.data.Rot[1] = 1.1, -0.7, 10.3
		h.data.Age, h.data.FireDuration = time.Hour, 123*time.Millisecond
		patch := binaryEntityNBT(t, map[string]any{
			"UniqueID": int64(123), "CustomName": "Renamed", "CustomNameVisible": int32(0),
			"OnGround": byte(1), "FallDistance": float32(1.25), "Yaw": float32(65), "Tags": []string{"kept"},
			"native": map[string]any{"list": []int32{123}},
		})
		if err := h.MergeNBT(tx, patch); err != nil {
			t.Error(err)
			return
		}
		if h.data.Pos[0] != 1.1 || h.data.Vel[2] != -0.7 || h.data.Age != time.Hour || h.data.FireDuration != 123*time.Millisecond {
			t.Errorf("unpatched state changed: position = %v, motion = %v, age = %v, fire = %v", h.data.Pos, h.data.Vel, h.data.Age, h.data.FireDuration)
		}
		if err := h.MergeNBT(tx, binaryEntityNBT(t, map[string]any{"Pitch": math.Inf(1), "Fire": int16(0)})); err == nil || h.data.Rot[1] != 10.3 || h.data.FireDuration != 123*time.Millisecond {
			t.Error("invalid pitch patch was not rejected atomically")
		}
		snapshot := h.NBT(tx)
		if saved, ok := snapshot["UniqueID"]; h.UUID() != id || ok && saved != h.UniqueID() {
			t.Errorf("forged ID: UUID = %v, native = %v", h.UUID(), saved)
		}
		if h.data.Name != "Renamed" || h.data.AlwaysShowNameTag || h.data.Rot != [2]float64{65, 10.3} || !h.data.OnGround || h.data.FallDistance != 1.25 {
			t.Errorf("merged name = %q, always = %v, rotation = %v, ground = %v, fall = %v", h.data.Name, h.data.AlwaysShowNameTag, h.data.Rot, h.data.OnGround, h.data.FallDistance)
		}
		patch["native"].(map[string]any)["list"].([]int32)[0] = 456
		snapshot["native"].(map[string]any)["list"].([]int32)[0] = 789
		if err := h.MergeNBT(tx, map[string]any{"NameTag": "", "OnGround": byte(0), "FallDistance": float32(0)}); err != nil {
			t.Error(err)
			return
		}
		data := binaryEntityNBT(t, h.NBT(tx))
		if h.data.Name != "" || h.data.AlwaysShowNameTag || h.data.OnGround || h.data.FallDistance != 0 || data["Tags"].([]any)[0] != "kept" || data["native"].(map[string]any)["list"].([]int32)[0] != 123 {
			t.Errorf("merge lost or retained stale data: %#v", data)
		}
	})
}

func TestEntityNBTBinaryLimits(t *testing.T) {
	const tick = time.Second / 20
	for _, tc := range []struct {
		ticks     int64
		fire, age int16
	}{{math.MaxInt64, math.MaxInt16, math.MaxInt16}, {math.MinInt64, 0, math.MinInt16}, {-1, 0, -1}, {0, 0, 0}} {
		h := entityFromData(testEntityType{}, 1, binaryEntityNBT(t, map[string]any{"Fire": tc.ticks, "Age": tc.ticks}))
		if h.data.FireDuration != time.Duration(tc.fire)*tick || h.data.Age != time.Duration(tc.age)*tick || !h.data.AlwaysShowNameTag {
			t.Errorf("%d ticks: fire = %v, age = %v, always = %v", tc.ticks, h.data.FireDuration, h.data.Age, h.data.AlwaysShowNameTag)
		}
	}
	for _, v := range []float64{math.Inf(1), math.Inf(-1), math.NaN()} {
		h := entityFromData(testEntityType{}, 1, binaryEntityNBT(t, map[string]any{"FallDistance": v, "Motion": []float64{v, 1, -10}}))
		if h.data.FallDistance != 0 || h.data.Vel != [3]float64{0, 1, -10} {
			t.Errorf("nonfinite %v: fall = %v, motion = %v", v, h.data.FallDistance, h.data.Vel)
		}
		h.data.FallDistance = v
		h.data.Age = time.Duration(math.MinInt64)
		h.data.FireDuration = time.Duration(math.MaxInt64)
		saved := binaryEntityNBT(t, h.encodeNBT())
		if saved["FallDistance"] != float32(0) || saved["Age"] != int16(math.MinInt16) || saved["Fire"] != int16(math.MaxInt16) {
			t.Errorf("saved fall = %v, age = %v, fire = %v", saved["FallDistance"], saved["Age"], saved["Fire"])
		}
	}
}

func TestEntityNBTBinaryVisibility(t *testing.T) {
	for _, tc := range []struct {
		data    map[string]any
		name    string
		visible bool
	}{
		{map[string]any{}, "", true},
		{map[string]any{"NameTag": "first", "CustomName": "second"}, "first", true},
		{map[string]any{"NameTag": "first", "CustomNameVisible": byte(0)}, "first", false},
		{map[string]any{"CustomName": "second", "CustomNameVisible": int64(1)}, "second", true},
		{map[string]any{"CustomNameVisible": byte(0)}, "", false},
	} {
		h := entityFromData(testEntityType{}, 7, binaryEntityNBT(t, tc.data))
		got := entityFromData(testEntityType{}, 7, binaryEntityNBT(t, h.encodeNBT()))
		if got.data.Name != tc.name || got.data.AlwaysShowNameTag != tc.visible {
			t.Errorf("%v: name = %q, always = %v", tc.data, got.data.Name, got.data.AlwaysShowNameTag)
		}
	}
}

func TestEntityNBTMergeIdentity(t *testing.T) {
	w := &World{}
	h := entityFromData(testEntityType{}, -9, binaryEntityNBT(t, map[string]any{"UniqueID": int64(-9)}))
	h.w = w
	id := h.UUID()
	other := id
	other[0] = 1
	patch := binaryEntityNBT(t, map[string]any{
		"UniqueID":      int64(6),
		"adamant:state": map[string]any{"UUID": vibrationUUIDNBT(other), "VehicleUUID": vibrationUUIDNBT(other)},
	})
	if err := h.MergeNBT(&Tx{w: w}, patch); err != nil {
		t.Fatal(err)
	}
	data := binaryEntityNBT(t, h.encodeNBT())
	reloaded := entityFromData(testEntityType{}, -9, data)
	if h.UUID() != id || reloaded.UUID() != id || data["UniqueID"] != int64(-9) || reloaded.pendingVehicle != uuid.Nil {
		t.Errorf("identity or vehicle changed: UUID = %v, vehicle = %v, payload = %v", reloaded.UUID(), reloaded.pendingVehicle, data)
	}
}
