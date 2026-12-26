package chunk_test

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// TestOldConnectionStatesAreMissing decodes palette entries of redstone
// wire, fire and chorus plants saved without the connections 1.26.60 added,
// and with them. Schema 0361 upgrades the first to the states connected to
// no side, which the chunk records as missing their connections, to be
// derived from their neighbours; the second are complete.
func TestOldConnectionStatesAreMissing(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	r := world.Overworld.Range()
	v := chunk.CurrentBlockVersion
	for _, tc := range []struct {
		entry   map[string]any
		missing string
	}{
		{map[string]any{"name": "minecraft:redstone_wire", "states": map[string]any{"redstone_signal": int32(7)}, "version": v},
			"[redstone_east redstone_north redstone_south redstone_west]"},
		{map[string]any{"name": "minecraft:fire", "states": map[string]any{"age": int32(3)}, "version": v},
			"[minecraft:connection_east minecraft:connection_north minecraft:connection_south minecraft:connection_up minecraft:connection_west]"},
		{map[string]any{"name": "minecraft:chorus_plant", "states": map[string]any{}, "version": v},
			"[minecraft:connection_down minecraft:connection_east minecraft:connection_north minecraft:connection_south minecraft:connection_up minecraft:connection_west]"},
		{map[string]any{"name": "minecraft:redstone_wire", "states": map[string]any{"redstone_signal": int32(7), "redstone_north": "side",
			"redstone_east": "none", "redstone_south": "side", "redstone_west": "none"}, "version": v}, "[]"},
		{map[string]any{"name": "minecraft:stone", "states": map[string]any{}, "version": v}, "[]"},
	} {
		var b bytes.Buffer
		b.Write([]byte{chunk.SubChunkVersion, 1, 0, 1 << 1})
		// Every block but the first of each word is the entry, the block at
		// (0, 1, 0) among them.
		for range 128 {
			b.Write([]byte{0xfe, 0xff, 0xff, 0xff})
		}
		b.Write([]byte{2, 0, 0, 0})
		enc := nbt.NewEncoderWithEncoding(&b, nbt.LittleEndian)
		if err := enc.Encode(map[string]any{"name": "minecraft:air", "states": map[string]any{}, "version": v}); err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(tc.entry); err != nil {
			t.Fatal(err)
		}
		data := chunk.SerialisedData{SubChunks: make([][]byte, (r.Height()>>4)+1)}
		data.SubChunks[(0-r.Min())>>4] = b.Bytes()
		c, err := chunk.DiskDecode(world.DefaultBlockRegistry, data, r)
		if err != nil {
			t.Fatal(err)
		}
		name, props, _ := world.DefaultBlockRegistry.RuntimeIDToState(c.Block(0, 1, 0, 0))
		var missing []string
		for _, s := range c.MissingBlockStates() {
			if s.Position == [3]int{0, 1, 0} {
				missing = s.Properties
			}
		}
		slices.Sort(missing)
		if fmt.Sprint(missing) != tc.missing {
			t.Errorf("%v is %s %v, missing %v, want %s", tc.entry["states"], name, props, missing, tc.missing)
		}
	}
}

func TestDiscPressUpgradesToStonecutter(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	r := world.Overworld.Range()
	v := chunk.CurrentBlockVersion
	for _, tc := range []struct {
		name    string
		states  map[string]any
		wantDir string
	}{
		{"default", map[string]any{}, "north"},
		{"cardinal", map[string]any{"minecraft:cardinal_direction": "east"}, "east"},
		{"extra_props", map[string]any{"minecraft:cardinal_direction": "south", "unknown_prop": uint8(1)}, "south"},
		{"invalid_dir", map[string]any{"minecraft:cardinal_direction": "up"}, "north"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			b.Write([]byte{chunk.SubChunkVersion, 1, 0, 0})
			if err := nbt.NewEncoderWithEncoding(&b, nbt.LittleEndian).Encode(map[string]any{
				"name": "minecraft:disc_press", "states": tc.states, "version": v,
			}); err != nil {
				t.Fatal(err)
			}
			data := chunk.SerialisedData{SubChunks: make([][]byte, (r.Height()>>4)+1)}
			data.SubChunks[(0-r.Min())>>4] = b.Bytes()
			c, err := chunk.DiskDecode(world.DefaultBlockRegistry, data, r)
			if err != nil {
				t.Fatalf("DiskDecode failed for disc_press %v: %v", tc.states, err)
			}
			name, props, ok := world.DefaultBlockRegistry.RuntimeIDToState(c.Block(0, 0, 0, 0))
			if !ok || name != "minecraft:stonecutter_block" {
				t.Fatalf("got (%s, %v, ok=%v), want minecraft:stonecutter_block", name, props, ok)
			}
			if got := props["minecraft:cardinal_direction"]; got != tc.wantDir {
				t.Fatalf("minecraft:cardinal_direction = %v, want %v", got, tc.wantDir)
			}
		})
	}
}

func TestDecodeRejectsInvalidPaletteBitWidths(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	r := world.Overworld.Range()
	for _, bits := range []byte{7, 9, 15, 17, 32} {
		var b bytes.Buffer
		b.Write([]byte{chunk.SubChunkVersion, 1, 0, bits << 1})
		data := chunk.SerialisedData{SubChunks: make([][]byte, (r.Height()>>4)+1)}
		data.SubChunks[(0-r.Min())>>4] = b.Bytes()
		if _, err := chunk.DiskDecode(world.DefaultBlockRegistry, data, r); err == nil {
			t.Errorf("block storage with bits=%d decoded without error", bits)
		}

		data = chunk.SerialisedData{
			Biomes:    []byte{bits << 1},
			SubChunks: make([][]byte, (r.Height()>>4)+1),
		}
		if _, err := chunk.DiskDecode(world.DefaultBlockRegistry, data, r); err == nil {
			t.Errorf("biome storage with bits=%d decoded without error", bits)
		}
	}
}
