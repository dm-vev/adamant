package chunk_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/gamedata"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func TestCanonicalStateMetadataDiskRoundTripAndCompaction(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	c := chunk.New(world.DefaultBlockRegistry, cube.Range{0, 15})
	stone, ok := world.DefaultBlockRegistry.StateToRuntimeID("minecraft:stone", nil)
	if !ok {
		t.Fatal("stone runtime ID missing")
	}
	states := []map[string]any{
		gamedata.BlockPropertiesWithDefaults("minecraft:oak_log", map[string]any{"axis": "x"}),
		gamedata.BlockPropertiesWithDefaults("minecraft:oak_log", map[string]any{"axis": "z"}),
	}
	ids := make([]uint32, len(states))
	for i, properties := range states {
		var err error
		ids[i], err = gamedata.BlockStateID("minecraft:oak_log", properties)
		if err != nil {
			t.Fatal(err)
		}
	}
	c.SetBlock(1, 2, 3, 0, stone)
	c.SetBlock(2, 2, 3, 0, stone)
	c.SetStateID(1, 2, 3, ids[0])
	c.SetStateID(2, 2, 3, ids[1])
	c.Compact()

	decoded, err := chunk.DiskDecode(world.DefaultBlockRegistry, chunk.Encode(c, chunk.DiskEncoding), cube.Range{0, 15})
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Block(1, 2, 3, 0) != stone || decoded.Block(2, 2, 3, 0) != stone {
		t.Fatal("disk round trip changed native runtime IDs")
	}
	if decoded.StateID(1, 2, 3) != ids[0] || decoded.StateID(2, 2, 3) != ids[1] {
		t.Fatalf("disk round trip lost distinct source states: %d, %d", decoded.StateID(1, 2, 3), decoded.StateID(2, 2, 3))
	}
	clone := decoded.Clone()
	if !clone.Equals(decoded) {
		t.Fatal("cloned chunk differs from source metadata chunk")
	}
	clone.SetStateID(1, 2, 3, ids[1])
	if clone.Equals(decoded) {
		t.Fatal("chunk equality ignored different source Java metadata")
	}
	if decoded.StateID(1, 2, 3) != ids[0] {
		t.Fatal("changing cloned source metadata changed the original chunk")
	}
}

func TestNativeWritesClearOnlyAffectedCanonicalMetadata(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	c := chunk.New(world.DefaultBlockRegistry, cube.Range{0, 15})
	stone, ok := world.DefaultBlockRegistry.StateToRuntimeID("minecraft:stone", nil)
	if !ok {
		t.Fatal("stone runtime ID missing")
	}
	id, err := gamedata.BlockStateID("minecraft:oak_log", gamedata.BlockPropertiesWithDefaults("minecraft:oak_log", map[string]any{"axis": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	c.SetBlock(1, 2, 3, 0, stone)
	c.SetBlock(2, 2, 3, 0, stone)
	c.SetStateID(1, 2, 3, id)
	c.SetStateID(2, 2, 3, id)

	c.SetBlock(1, 2, 3, 0, stone)
	if c.StateID(1, 2, 3) != 0 || c.StateID(2, 2, 3) != id {
		t.Fatal("native primary write did not clear only the affected cell metadata")
	}
	c.SetStateID(1, 2, 3, id)
	// Clearing an absent liquid layer must invalidate metadata even though the
	// native write otherwise takes the existing-air fast path.
	c.SetBlock(1, 2, 3, 1, world.DefaultBlockRegistry.AirRuntimeID())
	if c.StateID(1, 2, 3) != 0 {
		t.Fatal("liquid-layer native write retained primary source metadata")
	}
}

func TestMissingNativePropertyCanonicalizationPreservesCanonicalMetadata(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	c := chunk.New(world.DefaultBlockRegistry, cube.Range{0, 15})
	native, ok := world.DefaultBlockRegistry.StateToRuntimeID("minecraft:oak_log", map[string]any{"pillar_axis": "y"})
	if !ok {
		t.Fatal("oak log runtime ID missing")
	}
	id, err := gamedata.BlockStateID("minecraft:oak_log", gamedata.BlockPropertiesWithDefaults("minecraft:oak_log", map[string]any{"axis": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	c.SetBlock(4, 2, 5, 0, native)
	c.SetStateID(4, 2, 5, id)
	data := chunk.Encode(c, chunk.DiskEncoding)
	var nativePalette bytes.Buffer
	nativePalette.Write([]byte{chunk.SubChunkVersion, 1, 0, 0})
	if err := nbt.NewEncoderWithEncoding(&nativePalette, nbt.LittleEndian).Encode(map[string]any{
		"name": "minecraft:oak_log", "states": map[string]any{}, "version": chunk.CurrentBlockVersion,
		"adamant:java": map[string]any{"name": "minecraft:oak_log", "properties": map[string]any{"axis": "x"}},
	}); err != nil {
		t.Fatal(err)
	}
	data.SubChunks[0] = nativePalette.Bytes()
	c, err = chunk.DiskDecode(world.DefaultBlockRegistry, data, cube.Range{0, 15})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.MissingBlockStates()) == 0 {
		t.Fatal("test setup did not produce a missing native property")
	}
	if !c.CanonicalizeMissingBlockState(cube.Pos{4, 2, 5}, 0) {
		t.Fatal("failed to canonicalize missing native property")
	}
	if c.StateID(4, 2, 5) != id {
		t.Fatal("canonicalization discarded source Java metadata")
	}
}

func TestCanonicalizeMissingBlockStateWorldY(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	r := cube.Range{-64, 319}
	for _, y := range []int{-64, -1, 16, 64, 319} {
		c := chunk.New(world.DefaultBlockRegistry, r)
		native, ok := world.DefaultBlockRegistry.StateToRuntimeID("minecraft:oak_log", map[string]any{"pillar_axis": "y"})
		if !ok {
			t.Fatal("oak log runtime ID missing")
		}
		id, err := gamedata.BlockStateID("minecraft:oak_log", gamedata.BlockPropertiesWithDefaults("minecraft:oak_log", map[string]any{"axis": "x"}))
		if err != nil {
			t.Fatal(err)
		}
		c.SetBlock(15, int16(y), 15, 0, native)
		c.SetStateID(15, int16(y), 15, id)
		data := chunk.Encode(c, chunk.DiskEncoding)
		subIdx := (y - r.Min()) >> 4
		var nativePalette bytes.Buffer
		nativePalette.Write([]byte{chunk.SubChunkVersion, 1, byte(int8(y >> 4)), 0})
		if err := nbt.NewEncoderWithEncoding(&nativePalette, nbt.LittleEndian).Encode(map[string]any{
			"name": "minecraft:oak_log", "states": map[string]any{}, "version": chunk.CurrentBlockVersion,
			"adamant:java": map[string]any{"name": "minecraft:oak_log", "properties": map[string]any{"axis": "x"}},
		}); err != nil {
			t.Fatal(err)
		}
		data.SubChunks[subIdx] = nativePalette.Bytes()
		decoded, err := chunk.DiskDecode(world.DefaultBlockRegistry, data, r)
		if err != nil {
			t.Fatalf("y=%d: %v", y, err)
		}
		pos := cube.Pos{15, y, 15}
		if len(decoded.MissingBlockStates()) == 0 {
			t.Fatalf("y=%d: test setup did not produce a missing native property", y)
		}
		if !decoded.CanonicalizeMissingBlockState(pos, 0) {
			t.Fatalf("y=%d: failed to canonicalize corner block state", y)
		}
		if decoded.Block(15, int16(y), 15, 0) != native {
			t.Fatalf("y=%d: runtime ID changed after canonicalization", y)
		}
		if decoded.StateID(15, int16(y), 15) != id {
			t.Fatalf("y=%d: source state ID lost after canonicalization", y)
		}
		for _, missing := range decoded.MissingBlockStates() {
			if missing.Position == pos && missing.Layer == 0 {
				t.Fatalf("y=%d: missing block state was not cleared", y)
			}
		}
	}
}

func TestPaletteAddOverflowGuard(t *testing.T) {
	var p chunk.Palette
	for i := range math.MaxInt16 + 1 {
		idx, _ := p.Add(uint32(i))
		if idx != int16(i) {
			t.Fatalf("Add(%d) returned index %d, want %d", i, idx, i)
		}
	}
	if got := p.Len(); got != math.MaxInt16+1 {
		t.Fatalf("Len() = %d, want %d", got, math.MaxInt16+1)
	}
	if idx, resize := p.Add(0xdeadbeef); idx != -1 || resize {
		t.Fatalf("overflow Add() = (%d, %v), want (-1, false)", idx, resize)
	}
	if got := p.Len(); got != math.MaxInt16+1 {
		t.Fatalf("Len() after overflow = %d, want %d", got, math.MaxInt16+1)
	}

	world.DefaultBlockRegistry.Finalize()
	r := cube.Range{0, 15}
	var nativePalette bytes.Buffer
	nativePalette.Write([]byte{chunk.SubChunkVersion, 1, 0, 0})
	if err := nbt.NewEncoderWithEncoding(&nativePalette, nbt.LittleEndian).Encode(map[string]any{
		"name": "minecraft:oak_log", "states": map[string]any{}, "version": chunk.CurrentBlockVersion,
	}); err != nil {
		t.Fatal(err)
	}
	data := chunk.SerialisedData{SubChunks: [][]byte{nativePalette.Bytes()}}
	c, err := chunk.DiskDecode(world.DefaultBlockRegistry, data, r)
	if err != nil {
		t.Fatal(err)
	}
	pal := c.SubChunk(0).Layer(0).Palette()
	for i := pal.Len(); i <= math.MaxInt16; i++ {
		if idx, _ := pal.Add(uint32(0x10000000 + i)); idx < 0 {
			t.Fatalf("unexpected Add failure at %d", i)
		}
	}
	if len(c.MissingBlockStates()) == 0 {
		t.Fatal("test setup did not produce a missing native property")
	}
	if c.CanonicalizeMissingBlockState(cube.Pos{0, 0, 0}, 0) {
		t.Fatal("CanonicalizeMissingBlockState succeeded with full palette")
	}
}
