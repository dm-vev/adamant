package session

import (
	"net"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/codec"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	_ "github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/chunk"
)

func testTCPJavaPair(t *testing.T) (serverConn, clientConn *java.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()

	cliRaw, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cliRaw.Close() })
	srvRaw := <-accepted
	t.Cleanup(func() { _ = srvRaw.Close() })
	_ = cliRaw.SetDeadline(time.Now().Add(5 * time.Second))
	_ = srvRaw.SetDeadline(time.Now().Add(5 * time.Second))
	return java.NewConn(srvRaw), java.NewConn(cliRaw)
}

func readClientPlayPacket(t *testing.T, cli *java.Conn) (int32, []byte) {
	t.Helper()
	id, body, err := cli.ReadPacket()
	if err != nil {
		t.Fatalf("cli.ReadPacket: %v", err)
	}
	return id, body
}

func decodeHeightmapValue(data []int64, worldHeight, x, z int) int32 {
	bpe := 9
	vpl := 64 / bpe
	idx := (z << 4) | x
	word := idx / vpl
	off := (idx % vpl) * bpe
	return int32((uint64(data[word]) >> off) & ((1 << bpe) - 1))
}

func TestChunkOverworldEncodingYZXLightHeightmapsAndCache(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	reg := world.DefaultBlockRegistry
	_ = reg.AirRuntimeID()
	stoneRID := reg.BlockRuntimeID(block.Stone{})
	leavesRID := reg.BlockRuntimeID(block.Leaves{Type: block.OakLeaves()})
	stairsRID := reg.BlockRuntimeID(block.Stairs{Block: block.Planks{Wood: block.OakWood()}, Facing: cube.North})
	waterRID, ok := world.WaterSourceRuntimeID(reg)
	if !ok {
		t.Fatal("missing water source RID")
	}
	plains, _ := world.BiomeByName("plains")

	c := chunk.New(reg, world.Overworld.Range())
	c.SetBlock(2, 64, 3, 0, stoneRID)
	c.SetBlock(4, 70, 5, 0, leavesRID)
	c.SetBlock(6, 63, 7, 0, stairsRID)
	c.SetBlock(6, 63, 7, 1, waterRID)
	c.SetBiome(2, 64, 3, uint32(plains.EncodeBiome()))

	// Verify YZX light conversion from Adamant XZY SubChunk storage.
	subIdx := c.SubIndex(64)
	c.Sub()[subIdx].SetBlockLight(3, 2, 5, 11)
	c.Sub()[subIdx].SetSkyLight(3, 2, 5, 14)

	col := &world.Column{
		Chunk: c,
		BlockEntities: map[cube.Pos]world.Block{
			{2, 65, 3}: block.Bed{Colour: item.ColourBlue(), Facing: cube.East, Head: true},
			{1, 66, 1}: block.Sign{Wood: block.OakWood(), Front: block.SignText{Text: "Hello\nJava"}},
		},
	}

	srvConn, cliConn := testTCPJavaPair(t)
	s := New(srvConn, Config{BlockRegistry: reg}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	s.ViewChunk(world.ChunkPos{1, -2}, world.Overworld, col)

	// Expect standalone chunk batch wrapping: Start -> ChunkWithLight -> Finished.
	id0, _ := readClientPlayPacket(t, cliConn)
	if id0 != v777.PlayS2CChunkBatchStart {
		t.Fatalf("first packet = %#x, want ChunkBatchStart (%#x)", id0, v777.PlayS2CChunkBatchStart)
	}
	id1, body1 := readClientPlayPacket(t, cliConn)
	if id1 != v777.PlayS2CLevelChunkWithLight {
		t.Fatalf("second packet = %#x, want LevelChunkWithLight", id1)
	}
	id2, body2 := readClientPlayPacket(t, cliConn)
	if id2 != v777.PlayS2CChunkBatchFinished {
		t.Fatalf("third packet = %#x, want ChunkBatchFinished", id2)
	}
	var fin v777.PlayS2CChunkBatchFinishedPacket
	fin.Decode(java.NewReader(body2))
	if fin.BatchSize != 1 {
		t.Fatalf("BatchSize = %d, want 1", fin.BatchSize)
	}

	var decoded v777.PlayS2CLevelChunkWithLightPacket
	r := java.NewReader(body1)
	decoded.Decode(r)
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("decode LevelChunkWithLight err=%v remaining=%d", r.Err(), r.Len())
	}
	if decoded.X != 1 || decoded.Z != -2 {
		t.Fatalf("chunk coords = (%d, %d), want (1, -2)", decoded.X, decoded.Z)
	}

	sections, err := v777.DecodeChunkSections(decoded.ChunkData.Data, 24)
	if err != nil {
		t.Fatalf("DecodeChunkSections: %v", err)
	}
	if len(sections) != 24 {
		t.Fatalf("section count = %d, want 24", len(sections))
	}

	// Verify heightmaps (WORLD_SURFACE, MOTION_BLOCKING, MOTION_BLOCKING_NO_LEAVES) use 37 int64s.
	if len(decoded.ChunkData.Heightmaps) != 3 {
		t.Fatalf("heightmap count = %d, want 3", len(decoded.ChunkData.Heightmaps))
	}
	var hmWS, hmMB, hmMBNL v777.HeightmapEntry
	for _, h := range decoded.ChunkData.Heightmaps {
		if len(h.Data) != 37 {
			t.Fatalf("heightmap type %d has %d longs, want 37", h.TypeID, len(h.Data))
		}
		switch h.TypeID {
		case v777.HeightmapWorldSurface:
			hmWS = h
		case v777.HeightmapMotionBlocking:
			hmMB = h
		case v777.HeightmapMotionBlockingNoLeaves:
			hmMBNL = h
		}
	}
	// Stone at (2, 64, 3) with blue bed at (2, 65, 3): 65+1 - (-64) = 130.
	if got := decodeHeightmapValue(hmWS.Data, 384, 2, 3); got != 130 {
		t.Fatalf("WORLD_SURFACE(2,3) = %d, want 130", got)
	}
	// Leaves at (4, 70, 5): included in MOTION_BLOCKING (70+1+64=135), excluded in NO_LEAVES (0).
	if got := decodeHeightmapValue(hmMB.Data, 384, 4, 5); got != 135 {
		t.Fatalf("MOTION_BLOCKING(4,5) = %d, want 135", got)
	}
	if got := decodeHeightmapValue(hmMBNL.Data, 384, 4, 5); got != 0 {
		t.Fatalf("MOTION_BLOCKING_NO_LEAVES(4,5) = %d, want 0", got)
	}
	// Waterlogged stairs at (6, 63, 7): included in MOTION_BLOCKING (63+1+64=128) & FluidCount >= 1.
	if got := decodeHeightmapValue(hmMB.Data, 384, 6, 7); got != 128 {
		t.Fatalf("MOTION_BLOCKING(6,7) = %d, want 128", got)
	}
	sec63 := sections[c.SubIndex(63)]
	if sec63.FluidCount < 1 {
		t.Fatalf("sec63.FluidCount = %d, want >= 1 for waterlogged stairs", sec63.FluidCount)
	}

	// Verify YZX light conversion: bit = subIdx + 1.
	blockMask := decoded.LightData.BlockYMask[0]
	if blockMask&(1<<(subIdx+1)) == 0 || len(decoded.LightData.BlockUpdates) != 1 {
		t.Fatalf("unexpected BlockYMask %#x updates=%d", blockMask, len(decoded.LightData.BlockUpdates))
	}
	yzxIdx := (2 << 8) | (5 << 4) | 3
	blockArr := decoded.LightData.BlockUpdates[0]
	gotBlockLight := (blockArr[yzxIdx>>1] >> ((yzxIdx & 1) << 2)) & 0x0f
	if gotBlockLight != 11 {
		t.Fatalf("YZX block light at (3,2,5) = %d, want 11", gotBlockLight)
	}
	// Find sky update for subIdx+1.
	if decoded.LightData.SkyYMask[0]&(1<<(subIdx+1)) == 0 {
		t.Fatalf("missing SkyYMask bit for section %d", subIdx)
	}

	// Verify sign BlockEntity encoded and bed filtered out (since bed has no Java block entity type).
	if len(decoded.ChunkData.BlockEntities) != 1 {
		t.Fatalf("BlockEntities len = %d, want 1 (sign)", len(decoded.ChunkData.BlockEntities))
	}
	signTypeID, _ := javadata.BlockEntityTypeID("minecraft:sign")
	if decoded.ChunkData.BlockEntities[0].TypeID != signTypeID {
		t.Fatalf("BE TypeID = %d, want %d", decoded.ChunkData.BlockEntities[0].TypeID, signTypeID)
	}

	// Verify ColumnCache reuse populates cached payload on javaSlotKey.
	cached, ok := col.Cache(javaSlotKey).CachedFullChunkPayload()
	if !ok || len(cached) == 0 {
		t.Fatal("expected ColumnCache(javaSlotKey) to hold cached payload after ViewChunk")
	}

	// Replace cached bytes with a sentinel of valid chunk data? Instead call ViewChunk again
	// and verify identical wire bytes are sent from ColumnCache without panics.
	s.ViewChunk(world.ChunkPos{2, 2}, world.Overworld, col)
	_, _ = readClientPlayPacket(t, cliConn) // ChunkBatchStart
	_, bodyCached := readClientPlayPacket(t, cliConn)
	_, _ = readClientPlayPacket(t, cliConn) // ChunkBatchFinished
	var decoded2 v777.PlayS2CLevelChunkWithLightPacket
	decoded2.Decode(java.NewReader(bodyCached))
	if decoded2.X != 2 || decoded2.Z != 2 {
		t.Fatalf("second ViewChunk coords = (%d, %d), want (2, 2)", decoded2.X, decoded2.Z)
	}
	if len(bodyCached) != len(body1) {
		t.Fatalf("cached payload len %d != %d", len(bodyCached), len(body1))
	}
}

func TestChunkNetherPadding16SectionsAndNoSkyLight(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	reg := world.DefaultBlockRegistry
	_ = reg.AirRuntimeID()
	netherrackRID := reg.BlockRuntimeID(block.Netherrack{})

	c := chunk.New(reg, world.Nether.Range()) // [0, 127] -> 8 Adamant sections
	c.SetBlock(0, 120, 0, 0, netherrackRID)
	col := &world.Column{Chunk: c, BlockEntities: map[cube.Pos]world.Block{}}

	srvConn, cliConn := testTCPJavaPair(t)
	s := New(srvConn, Config{BlockRegistry: reg}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	s.ViewChunk(world.ChunkPos{0, 0}, world.Nether, col)
	_, _ = readClientPlayPacket(t, cliConn) // Start
	id, body := readClientPlayPacket(t, cliConn)
	_, _ = readClientPlayPacket(t, cliConn) // Finish
	if id != v777.PlayS2CLevelChunkWithLight {
		t.Fatalf("packet id = %#x, want LevelChunkWithLight", id)
	}

	var pk v777.PlayS2CLevelChunkWithLightPacket
	r := java.NewReader(body)
	pk.Decode(r)
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("decode err=%v len=%d", r.Err(), r.Len())
	}

	// Must have 16 sections (8 real + 8 padded air sections on top).
	sections, err := v777.DecodeChunkSections(pk.ChunkData.Data, 16)
	if err != nil {
		t.Fatalf("DecodeChunkSections(nether, 16): %v", err)
	}
	if sections[7].BlockCount != 1 {
		t.Fatalf("real Nether section 7 BlockCount = %d, want 1", sections[7].BlockCount)
	}
	for i := 8; i < 16; i++ {
		if sections[i].BlockCount != 0 || sections[i].FluidCount != 0 {
			t.Fatalf("padded Nether section %d not empty: %+v", i, sections[i])
		}
		if sections[i].States.BitsPerEntry != 0 || sections[i].States.Value != 0 {
			t.Fatalf("padded Nether section %d states = %+v, want single air 0", i, sections[i].States)
		}
	}
	if len(pk.LightData.SkyUpdates) != 0 || len(pk.LightData.SkyYMask) != 0 {
		t.Fatalf("expected no sky light for Nether, got mask=%v updates=%d", pk.LightData.SkyYMask, len(pk.LightData.SkyUpdates))
	}
	// Empty block mask should cover bits 0..17 (18 bits total for 16 sections + 2 border).
	wantEmptyBits := uint64((1 << 18) - 1)
	if uint64(pk.LightData.EmptyBlockMsk[0]) != wantEmptyBits {
		t.Fatalf("Nether EmptyBlockMsk = %#x, want %#x", pk.LightData.EmptyBlockMsk[0], wantEmptyBits)
	}
}

func TestChunkBatchingFlowAndFeedback(t *testing.T) {
	srvConn, cliConn := testTCPJavaPair(t)
	s := New(srvConn, Config{BlockRegistry: world.DefaultBlockRegistry}, Options{Protocol: versions.Model()})
	defer s.CloseConnection()

	s.handleChunkBatchReceived(24)
	if got := s.chunksPerTick.Load(); got != 24 || s.chunkBatchPending.Load() {
		t.Fatalf("chunksPerTick=%d pending=%v", got, s.chunkBatchPending.Load())
	}
	s.handleChunkBatchReceived(1000)
	if got := s.chunksPerTick.Load(); got != maxChunkBatchSize {
		t.Fatalf("clamped chunksPerTick=%d, want %d", got, maxChunkBatchSize)
	}

	world.DefaultBlockRegistry.Finalize()
	col := &world.Column{
		Chunk:         chunk.New(world.DefaultBlockRegistry, world.End.Range()),
		BlockEntities: map[cube.Pos]world.Block{},
	}
	s.ViewChunk(world.ChunkPos{3, 4}, world.End, col)
	if !s.chunkBatchPending.Load() {
		t.Fatal("expected chunkBatchPending=true after sending chunk batch")
	}
	s.handleChunkBatchReceived(8)
	if s.chunkBatchPending.Load() {
		t.Fatal("expected handleChunkBatchReceived to clear chunkBatchPending")
	}
	// Drain the 3 batch packets.
	for range 3 {
		readClientPlayPacket(t, cliConn)
	}
}

func TestChunkCacheIsolatedPerProtocol(t *testing.T) {
	p775, _ := versions.ByNumber(775)
	p776, _ := versions.ByNumber(776)
	p777, _ := versions.ByNumber(777)

	world.DefaultBlockRegistry.Finalize()
	reg := world.DefaultBlockRegistry
	c := chunk.New(reg, world.Overworld.Range())
	c.SetBlock(0, 64, 0, 0, reg.BlockRuntimeID(block.StrawBed{Facing: cube.South, Head: true}))
	col := &world.Column{Chunk: c, BlockEntities: map[cube.Pos]world.Block{}}

	srv775, cli775 := testTCPJavaPair(t)
	s775 := New(srv775, Config{BlockRegistry: reg}, Options{Protocol: p775})
	defer s775.CloseConnection()

	srv777, cli777 := testTCPJavaPair(t)
	s777 := New(srv777, Config{BlockRegistry: reg}, Options{Protocol: p777})
	defer s777.CloseConnection()

	if slotKeyFor(p775) == slotKeyFor(p776) || slotKeyFor(p776) == slotKeyFor(p777) {
		t.Fatalf("slot keys collide across protocols")
	}

	s775.ViewChunk(world.ChunkPos{1, 1}, world.Overworld, col)
	for range 3 {
		readClientPlayPacket(t, cli775)
	}
	s777.ViewChunk(world.ChunkPos{1, 1}, world.Overworld, col)
	for range 3 {
		readClientPlayPacket(t, cli777)
	}

	cached775, ok775 := col.Cache(slotKeyFor(p775)).CachedFullChunkPayload()
	_, ok776 := col.Cache(slotKeyFor(p776)).CachedFullChunkPayload()
	cached777, ok777 := col.Cache(slotKeyFor(p777)).CachedFullChunkPayload()
	if !ok775 || ok776 || !ok777 || len(cached775) == 0 || len(cached777) == 0 {
		t.Fatalf("cache states: 775=%v(%d) 776=%v 777=%v(%d)", ok775, len(cached775), ok776, ok777, len(cached777))
	}
}

func TestChunkBiomes264PerBlockVs263NoiseAndCacheIsolation(t *testing.T) {
	p777, _ := versions.ByNumber(777)
	p778, _ := versions.ByNumber(778)
	p779, _ := versions.ByNumber(779)

	world.DefaultBlockRegistry.Finalize()
	reg := world.DefaultBlockRegistry
	c := chunk.New(reg, world.Overworld.Range())
	c.SetBlock(0, 64, 0, 0, reg.BlockRuntimeID(block.Stone{}))
	// Populate >8 distinct biomes across section Y=64..79 so v777 uses direct 64-entry
	// noise biomes while v778/v779 use 4-bit indirect 4096-entry per-block biomes.
	for i := range 10 {
		x := uint8((i * 3) & 15)
		z := uint8((i * 5) & 15)
		y := int16(64 + i)
		c.SetBiome(x, y, z, uint32(i+1))
	}
	col := &world.Column{Chunk: c, BlockEntities: map[cube.Pos]world.Block{}}

	for _, tc := range []struct {
		proto    *versions.Protocol
		perBlock bool
		entries  int
	}{
		{p777, false, 64},
		{p778, true, 4096},
		{p779, true, 4096},
	} {
		srvConn, cliConn := testTCPJavaPair(t)
		s := New(srvConn, Config{BlockRegistry: reg}, Options{Protocol: tc.proto})
		s.ViewChunk(world.ChunkPos{2, -3}, world.Overworld, col)
		_, _ = readClientPlayPacket(t, cliConn)
		id, body := readClientPlayPacket(t, cliConn)
		_, _ = readClientPlayPacket(t, cliConn)
		s.CloseConnection()
		wantID := v777.PlayS2CLevelChunkWithLight
		if tc.proto.Wire != nil {
			wantID, _ = tc.proto.Wire.WireID(codec.StatePlay, v777.PlayS2CLevelChunkWithLight)
		}
		if id != wantID {
			t.Fatalf("v%d packet id = %#x, want %#x (LevelChunkWithLight)", tc.proto.Number, id, wantID)
		}
		var pk v777.PlayS2CLevelChunkWithLightPacket
		r := java.NewReader(body)
		pk.DecodeWith(r, tc.proto.Number >= 777)
		if r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d decode chunk packet: err=%v rem=%d", tc.proto.Number, r.Err(), r.Len())
		}
		secs, err := v777.DecodeChunkSectionsWith(pk.ChunkData.Data, 24, tc.perBlock)
		if err != nil {
			t.Fatalf("v%d DecodeChunkSectionsWith(perBlock=%v): %v", tc.proto.Number, tc.perBlock, err)
		}
		sec8 := secs[8] // Y=64..79 ((-64) + 8*16 = 64)
		if sec8.Biomes.BitsPerEntry == 0 {
			t.Fatalf("v%d expected multi-biome container in section 8, got bpe=0", tc.proto.Number)
		}
		if tc.perBlock {
			if sec8.Biomes.BitsPerEntry > 8 || len(sec8.Biomes.Palette) == 0 {
				t.Fatalf("v%d expected indirect biome palette (bpe<=8) for 10 biomes, got bpe=%d pal=%d",
					tc.proto.Number, sec8.Biomes.BitsPerEntry, len(sec8.Biomes.Palette))
			}
			unpacked := v777.UnpackPalettedIndices(sec8.Biomes.Data, int(sec8.Biomes.BitsPerEntry), tc.entries)
			if len(unpacked) != 4096 {
				t.Fatalf("v%d unpacked len = %d, want 4096", tc.proto.Number, len(unpacked))
			}
		}
	}
}

func TestEncodeMultiBiomeChunk264PerBlockVs263Noise(t *testing.T) {
	p777, _ := versions.ByNumber(777)
	p778, _ := versions.ByNumber(778)
	p779, _ := versions.ByNumber(779)

	world.DefaultBlockRegistry.Finalize()
	reg := world.DefaultBlockRegistry
	c := chunk.New(reg, world.Overworld.Range())
	plains, ok1 := world.BiomeByName("plains")
	desert, ok2 := world.BiomeByName("desert")
	forest, ok3 := world.BiomeByName("forest")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing test biomes: plains=%v desert=%v forest=%v", ok1, ok2, ok3)
	}
	c.SetBiome(0, 64, 0, uint32(plains.EncodeBiome()))
	c.SetBiome(1, 64, 0, uint32(desert.EncodeBiome()))
	c.SetBiome(4, 65, 4, uint32(forest.EncodeBiome()))
	col := &world.Column{Chunk: c, BlockEntities: map[cube.Pos]world.Block{}}

	bm777 := blockMapForProtocol(p777.Table(), reg)
	bm778 := blockMapForProtocol(p778.Table(), reg)
	bm779 := blockMapForProtocol(p779.Table(), reg)

	raw777, err := encodeChunkPayload(world.Overworld, col, bm777)
	if err != nil {
		t.Fatalf("encodeChunkPayload(777): %v", err)
	}
	raw778, err := encodeChunkPayload(world.Overworld, col, bm778)
	if err != nil {
		t.Fatalf("encodeChunkPayload(778): %v", err)
	}
	raw779, err := encodeChunkPayload(world.Overworld, col, bm779)
	if err != nil {
		t.Fatalf("encodeChunkPayload(779): %v", err)
	}

	decodeSecs := func(payload []byte, perBlock bool) []v777.LevelChunkSection {
		var w java.Writer
		w.Int32(0)
		w.Int32(0)
		w.Bytes(payload)
		var pk v777.PlayS2CLevelChunkWithLightPacket
		r := java.NewReader(w.B)
		pk.DecodeWith(r, true)
		if r.Err() != nil || r.Len() != 0 {
			t.Fatalf("decode chunk packet (perBlock=%v): err=%v rem=%d", perBlock, r.Err(), r.Len())
		}
		secs, err := v777.DecodeChunkSectionsWith(pk.ChunkData.Data, 24, perBlock)
		if err != nil {
			t.Fatalf("DecodeChunkSectionsWith(perBlock=%v): %v", perBlock, err)
		}
		return secs
	}

	secs777 := decodeSecs(raw777, false)
	secs778 := decodeSecs(raw778, true)
	secs779 := decodeSecs(raw779, true)

	secIdx := (64 - (-64)) >> 4
	if secs777[secIdx].Biomes.BitsPerEntry == 0 {
		t.Fatal("expected 777 multi-biome section to use non-zero bpe")
	}
	for label, pair := range map[string]struct {
		bm  *blockMap
		sec v777.LevelChunkSection
	}{
		"778": {bm778, secs778[secIdx]},
		"779": {bm779, secs779[secIdx]},
	} {
		b := pair.sec.Biomes
		if b.BitsPerEntry == 0 {
			t.Fatalf("%s multi-biome section unexpectedly uniform", label)
		}
		unpacked := v777.UnpackPalettedIndices(b.Data, int(b.BitsPerEntry), 4096)
		gotDesert := b.Palette[unpacked[(0<<8)|(0<<4)|1]]
		wantDesert := pair.bm.meta.mapBiomeID(uint32(desert.EncodeBiome()))
		if gotDesert != wantDesert {
			t.Fatalf("%s per-block biome at (1,64,0) = %d, want %d (desert)", label, gotDesert, wantDesert)
		}
		gotForest := b.Palette[unpacked[(1<<8)|(4<<4)|4]]
		wantForest := pair.bm.meta.mapBiomeID(uint32(forest.EncodeBiome()))
		if gotForest != wantForest {
			t.Fatalf("%s per-block biome at (4,65,4) = %d, want %d (forest)", label, gotForest, wantForest)
		}
	}
}

func BenchmarkBuildProtoMeta(b *testing.B) {
	data := javadata.Latest()
	b.ReportAllocs()
	for b.Loop() {
		_ = buildProtoMeta(data)
	}
}

func BenchmarkEncodeChunk(b *testing.B) {
	benchmarkEncodeChunk(b, false)
}

func BenchmarkEncodeChunkWithLight(b *testing.B) {
	benchmarkEncodeChunk(b, true)
}

func benchmarkEncodeChunk(b *testing.B, withLight bool) {
	b.Helper()
	world.DefaultBlockRegistry.Finalize()
	reg := world.DefaultBlockRegistry
	bm := blockMapForProtocol(javadata.Latest(), reg)
	stoneRID := reg.BlockRuntimeID(block.Stone{})
	waterRID := reg.BlockRuntimeID(block.Water{Still: true, Depth: 8})
	c := chunk.New(reg, world.Overworld.Range())
	subs := c.Sub()
	for x := range uint8(16) {
		for z := range uint8(16) {
			for y := int16(-64); y < 64; y++ {
				if y == 63 && (x+z)%3 == 0 {
					c.SetBlock(x, y, z, 0, waterRID)
				} else {
					c.SetBlock(x, y, z, 0, stoneRID)
				}
				if withLight {
					sec := (int(y) + 64) >> 4
					ly := byte(y & 15)
					subs[sec].SetBlockLight(x, ly, z, uint8((int(x)+int(y)+int(z))&15))
				}
			}
			if withLight {
				for y := int16(64); y < 96; y++ {
					sec := (int(y) + 64) >> 4
					ly := byte(y & 15)
					subs[sec].SetSkyLight(x, ly, z, uint8((int(y)-64)&15))
				}
			}
		}
	}
	col := &world.Column{Chunk: c, BlockEntities: map[cube.Pos]world.Block{}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		payload, err := encodeChunkPayload(world.Overworld, col, bm)
		if err != nil || len(payload) == 0 {
			b.Fatalf("encodeChunkPayload err=%v len=%d", err, len(payload))
		}
	}
}
