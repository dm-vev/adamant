package world_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

const mapPixels = 128 * 128

func TestMapSnapshotIsolation(t *testing.T) {
	for _, source := range []string{"provider", "staged"} {
		t.Run(source, func(t *testing.T) {
			p := newSidecarProvider()
			w := world.Config{Synchronous: true, Provider: p}.New()
			defer w.Close()
			data := world.MapData{
				ID: -9, Colors: make([]byte, mapPixels), NativeColors: make([]byte, mapPixels*4),
				NativeNBT:   map[string]any{"list": []any{map[string]any{"ints": []int32{42}}}},
				Decorations: []world.MapDecoration{{NativeNBT: map[string]any{"bytes": []byte{3}}}},
			}
			mutate := func(m world.MapData) {
				m.Colors[0], m.NativeColors[len(m.NativeColors)-1] = 9, 10
				m.NativeNBT["list"].([]any)[0].(map[string]any)["ints"].([]int32)[0]++
				m.Decorations[0].NativeNBT["bytes"].([]byte)[0]++
				m.Decorations[0].Label = "changed"
			}
			load := func() world.MapData {
				t.Helper()
				m, err := w.MapData(data.ID)
				if err != nil {
					t.Fatal(err)
				}
				if m.Colors[0] != 0 || m.NativeColors[len(m.NativeColors)-1] != 0 || m.Decorations[0].Label != "" {
					t.Error("pixel or decoration buffers shared with a previous snapshot")
				}
				if m.NativeNBT["list"].([]any)[0].(map[string]any)["ints"].([]int32)[0] != 42 || m.Decorations[0].NativeNBT["bytes"].([]byte)[0] != 3 {
					t.Error("map or decoration NBT shared with a previous snapshot")
				}
				return m
			}
			if source == "provider" {
				if err := p.StoreMap(data); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := w.StoreMapData(data); err != nil {
					t.Fatal(err)
				}
				mutate(data)
			}
			mutate(load())
			load()
		})
	}
}

func TestMapProviderSnapshotBuffers(t *testing.T) {
	p := newSidecarProvider()
	w := world.Config{Synchronous: true, Provider: p}.New()
	defer w.Close()
	pos := cube.Pos{1, 64, 2}
	data := world.MapData{
		ID: -1, NativeColors: make([]byte, mapPixels*4),
		PixelPatch:     &world.MapPixelPatch{Width: 1, Height: 1, Colors: []byte{18}},
		TrackedObjects: []world.MapTrackedObject{{Block: &pos}},
	}
	copy(data.NativeColors, []byte{255, 0, 0, 1})
	if err := p.StoreMap(data); err != nil {
		t.Fatal(err)
	}
	got, err := w.MapData(data.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Colors[0] != 18 || got.NativeColors[3] != 1 {
		t.Fatal("native-only map lost its exact alpha or packed red pixel")
	}
	got.PixelPatch.Colors[0] = 0
	got.PixelPatch.X++
	got.TrackedObjects[0].Block[0]++
	got.TrackedObjects[0].Block = nil
	if data.PixelPatch.Colors[0] != 18 || data.PixelPatch.X != 0 || pos[0] != 1 || data.TrackedObjects[0].Block == nil {
		t.Fatal("provider still shares the patch or tracked block with its caller")
	}
}

func TestMapProviderValidation(t *testing.T) {
	p := newSidecarProvider()
	w := world.Config{Synchronous: true, Provider: p}.New()
	defer w.Close()
	for _, data := range []world.MapData{
		{ID: -1, Scale: 5, Colors: make([]byte, mapPixels)},
		{ID: -2, Scale: 64, NativeColors: make([]byte, mapPixels*4)},
		{ID: -3, Colors: make([]byte, mapPixels-1), NativeColors: make([]byte, mapPixels*4-1)},
	} {
		if err := w.StoreMapData(data); !errors.Is(err, world.ErrInvalidMapData) {
			t.Errorf("store map %d: got %v, want invalid map data", data.ID, err)
		}
		if err := p.StoreMap(data); err != nil {
			t.Fatal(err)
		}
		if _, err := w.MapData(data.ID); !errors.Is(err, world.ErrInvalidMapData) {
			t.Errorf("load map %d: got %v, want invalid map data", data.ID, err)
		}
	}
}

func TestMapScaleAcrossNegativeGridBoundary(t *testing.T) {
	w := world.Config{Synchronous: true, Provider: newSidecarProvider()}.New()
	defer w.Close()
	m, err := w.CreateMap(cube.Pos{-65, 0, -64}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if m.CenterX != -128 || m.CenterZ != 0 {
		t.Fatalf("centre = (%d, %d), want (-128, 0)", m.CenterX, m.CenterZ)
	}
	m.Colors[0] = 9
	if err = w.StoreMapData(m); err != nil {
		t.Fatal(err)
	}
	child, err := w.ScaleMap(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if child.ID == m.ID || child.ParentID != m.ID || child.Scale != 1 || child.CenterX != -192 || child.CenterZ != 64 || child.Colors[0] != 0 {
		t.Fatalf("scaled map %d from %d: scale %d, centre (%d, %d), pixel %d", child.ID, child.ParentID, child.Scale, child.CenterX, child.CenterZ, child.Colors[0])
	}
	locked, err := w.LockMap(m.ID)
	if err != nil || !locked.Locked || locked.Colors[0] != 9 {
		t.Fatalf("locking the original map did not preserve its pixel: %v", err)
	}
	largest, err := w.CreateMap(cube.Pos{}, 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{locked.ID, largest.ID} {
		if _, err := w.ScaleMap(id); !errors.Is(err, world.ErrInvalidMapData) {
			t.Errorf("scale map %d: got %v, want invalid map data", id, err)
		}
	}
}

func TestMapPixelPatchAtLowerEdge(t *testing.T) {
	w := world.Config{Dim: world.Nether, Synchronous: true, Provider: newSidecarProvider()}.New()
	defer w.Close()
	m, err := w.CreateMap(cube.Pos{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	player := cube.Pos{-64, 0, 63}
	m, err = w.UpdateMap(m.ID, player)
	if err != nil {
		t.Fatal(err)
	}
	patch := m.PixelPatch
	if !m.ColorsChanged || patch == nil || patch.X < 0 || patch.Y < 0 || patch.Width <= 0 || patch.Height <= 0 ||
		patch.X+patch.Width > 128 || patch.Y+patch.Height != 128 || len(patch.Colors) != patch.Width*patch.Height {
		t.Fatal("expected a bounded patch ending on row 127")
	}
	for row := range patch.Height {
		offset := (patch.Y+row)*128 + patch.X
		if !bytes.Equal(patch.Colors[row*patch.Width:(row+1)*patch.Width], m.Colors[offset:offset+patch.Width]) {
			t.Fatalf("patch row %d differs from the full texture", row)
		}
	}
	patch.Colors[0] ^= 1
	if patch.Colors[0] == m.Colors[patch.Y*128+patch.X] {
		t.Fatal("patch aliases the full texture")
	}
	again, err := w.UpdateMap(m.ID, player)
	if err != nil || again.ColorsChanged || again.PixelPatch != nil {
		t.Fatalf("repeated scan returned an update or failed: %v", err)
	}
}

func BenchmarkMapDataStaged(b *testing.B) {
	w := world.Config{Synchronous: true, Provider: newSidecarProvider()}.New()
	defer w.Close()
	m, err := w.CreateMap(cube.Pos{}, 0)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := w.MapData(m.ID); err != nil {
			b.Fatal(err)
		}
	}
}
