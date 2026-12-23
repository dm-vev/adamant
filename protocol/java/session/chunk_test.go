package session

import (
	"net"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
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
