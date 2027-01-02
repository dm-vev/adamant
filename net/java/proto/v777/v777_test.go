package v777

import (
	"bytes"
	"net"
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/net/java"
)

func assertRoundTrip[P interface {
	Packet
	comparable
}](t *testing.T, want P) {
	t.Helper()
	var w java.Writer
	want.Encode(&w)
	if err := w.Err(); err != nil {
		t.Fatalf("Encode(%T id=0x%02X): %v", want, want.ID(), err)
	}
	r := java.NewReader(w.B)
	var got P
	// P is a pointer type (e.g., *PlayS2CLoginPacket); allocate underlying struct.
	ptr := reflect.New(reflect.TypeOf(want).Elem()).Interface().(P)
	ptr.Decode(r)
	if err := r.Err(); err != nil {
		t.Fatalf("Decode(%T id=0x%02X): %v (bytes=%x)", want, want.ID(), err, w.B)
	}
	if r.Len() != 0 {
		t.Fatalf("Decode(%T id=0x%02X): %d trailing bytes left (bytes=%x)", want, want.ID(), r.Len(), w.B)
	}
	got = ptr
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip mismatch for %T:\n got: %#v\nwant: %#v", want, got, want)
	}
}

func assertPacketRT(t *testing.T, want Packet) {
	t.Helper()
	var w java.Writer
	want.Encode(&w)
	if err := w.Err(); err != nil {
		t.Fatalf("Encode(%T id=0x%02X): %v", want, want.ID(), err)
	}
	r := java.NewReader(w.B)
	got := reflect.New(reflect.TypeOf(want).Elem()).Interface().(Packet)
	got.Decode(r)
	if err := r.Err(); err != nil {
		t.Fatalf("Decode(%T id=0x%02X): %v (bytes=%x)", want, want.ID(), err, w.B)
	}
	if r.Len() != 0 {
		t.Fatalf("Decode(%T id=0x%02X): %d trailing bytes left", want, want.ID(), r.Len())
	}
	if got.ID() != want.ID() {
		t.Fatalf("ID mismatch: got 0x%02X, want 0x%02X", got.ID(), want.ID())
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip mismatch for %T:\n got: %#v\nwant: %#v", want, got, want)
	}
}

// assertLossyPacketRT verifies packets that quantize fields on the wire (LpVec3, Angle)
// by checking clean decode with zero trailing bytes and byte-identical re-encoding.
func assertLossyPacketRT(t *testing.T, want Packet) {
	t.Helper()
	var w1 java.Writer
	want.Encode(&w1)
	if err := w1.Err(); err != nil {
		t.Fatalf("Encode(%T id=0x%02X): %v", want, want.ID(), err)
	}
	r := java.NewReader(w1.B)
	got := reflect.New(reflect.TypeOf(want).Elem()).Interface().(Packet)
	got.Decode(r)
	if err := r.Err(); err != nil || r.Len() != 0 {
		t.Fatalf("Decode(%T id=0x%02X): err=%v rem=%d", want, want.ID(), r.Err(), r.Len())
	}
	var w2 java.Writer
	got.Encode(&w2)
	if err := w2.Err(); err != nil || !bytes.Equal(w1.B, w2.B) {
		t.Fatalf("re-encode mismatch for %T: err=%v\n got: %x\nwant: %x", want, err, w2.B, w1.B)
	}
}

func testUUID(seed byte) [16]byte {
	var id [16]byte
	for i := range id {
		id[i] = seed + byte(i)
	}
	return id
}

func TestPrimitivesAndPackedCoords(t *testing.T) {
	// OptionalVarInt: None -> 0x00, Some(0) -> 0x01, Some(3) -> 0x04.
	var w java.Writer
	WriteOptionalVarInt(&w, java.None[int32]())
	WriteOptionalVarInt(&w, java.Some[int32](0))
	WriteOptionalVarInt(&w, java.Some[int32](3))
	if !bytes.Equal(w.B, []byte{0x00, 0x01, 0x04}) {
		t.Fatalf("OptionalVarInt bytes = %x, want 000104", w.B)
	}
	r := java.NewReader(w.B)
	if v := ReadOptionalVarInt(r); v.Set {
		t.Fatalf("expected unset OptionalVarInt, got %+v", v)
	}
	if v := ReadOptionalVarInt(r); !v.Set || v.Val != 0 {
		t.Fatalf("expected Some(0), got %+v", v)
	}
	if v := ReadOptionalVarInt(r); !v.Set || v.Val != 3 {
		t.Fatalf("expected Some(3), got %+v", v)
	}

	// SectionPos & ChunkPos with negative coordinates.
	for _, s := range []SectionPos{{0, 0, 0}, {-12, -4, 31}, {2097151, -524288, -2097152}} {
		if got := UnpackSectionPos(s.Pack()); got != s {
			t.Fatalf("SectionPos(%+v) -> %+v", s, got)
		}
	}
	for _, c := range []ChunkPos{{0, 0}, {-1, -1}, {-345, 987654}} {
		if got := UnpackChunkPos(c.Pack()); got != c {
			t.Fatalf("ChunkPos(%+v) -> %+v", c, got)
		}
	}

	// LpVec3: zero vector must be single 0x00 byte; scaled/huge vectors round-trip within 1/16383*scale.
	var zw java.Writer
	EncodeLpVec3(&zw, Vec3{})
	if !bytes.Equal(zw.B, []byte{0x00}) {
		t.Fatalf("LpVec3 zero bytes = %x, want 00", zw.B)
	}
	for _, vec := range []Vec3{{0.5, -0.25, 0.75}, {-1.8, 3.2, 0.1}, {150.25, -42.5, 999.75}} {
		var lw java.Writer
		EncodeLpVec3(&lw, vec)
		lr := java.NewReader(lw.B)
		got := DecodeLpVec3(lr)
		if lr.Err() != nil || lr.Len() != 0 {
			t.Fatalf("LpVec3 decode err=%v rem=%d", lr.Err(), lr.Len())
		}
		if d := max(absf(got.X-vec.X), max(absf(got.Y-vec.Y), absf(got.Z-vec.Z))); d > 0.08 {
			t.Fatalf("LpVec3(%+v) -> %+v delta=%v", vec, got, d)
		}
	}

	// VecDelta Linear and Stepped.
	for _, tc := range []struct {
		d        VecDelta
		onGround bool
	}{
		{VecDelta{XA: 120, YA: -4096, ZA: 33}, true},
		{VecDelta{Steps: []VecDeltaStep{{Ticks: 2, XA: 10, YA: -20, ZA: 30}, {Ticks: 4, XA: -5, YA: 6, ZA: -7}}}, false},
	} {
		var vw java.Writer
		tc.d.encode(&vw, tc.onGround)
		vr := java.NewReader(vw.B)
		got, og := decodeVecDelta(vr)
		if vr.Err() != nil || vr.Len() != 0 || og != tc.onGround || !reflect.DeepEqual(got, tc.d) {
			t.Fatalf("VecDelta round-trip failed: got=%+v og=%v err=%v", got, og, vr.Err())
		}
	}
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestHandshakeStatusAndLoginPackets(t *testing.T) {
	packets := []Packet{
		&HandshakeIntentionPacket{ProtocolVersion: ProtocolVersion, HostName: "mc.example.com", Port: 25565, Intention: IntentionLogin},
		&StatusRequestPacket{},
		&StatusResponsePacket{JSON: `{"version":{"name":"26.3","protocol":777}}`},
		&StatusPingPacket{Time: 123456789},
		&StatusPongPacket{Time: 123456789},
		&LoginDisconnectPacket{ReasonJSON: `{"text":"bye"}`},
		&LoginHelloS2CPacket{ServerID: "", PublicKey: []byte{1, 2, 3, 4}, Challenge: []byte{5, 6, 7, 8}, ShouldAuthenticate: true},
		&LoginFinishedPacket{
			Profile: GameProfile{
				ID:   testUUID(1),
				Name: "Alex",
				Properties: []ProfileProperty{
					{Name: "textures", Value: "e30=", Signature: java.Some("sig123")},
					{Name: "cape", Value: "e30=", Signature: java.None[string]()},
				},
			},
			SessionID: testUUID(99),
		},
		&LoginCompressionPacket{Threshold: 256},
		&LoginCustomQueryPacket{TransactionID: 7, Channel: "adamant:auth", Data: []byte{9, 8, 7}},
		&LoginCookieRequestPacket{Key: "adamant:token"},
		&LoginHelloC2SPacket{Name: "Steve", ProfileID: testUUID(2)},
		&LoginKeyPacket{KeyBytes: []byte{0xAA, 0xBB}, EncryptedChallenge: []byte{0xCC, 0xDD}},
		&LoginCustomQueryAnswerPacket{TransactionID: 7, Payload: java.Some([]byte{1, 2})},
		&LoginCustomQueryAnswerPacket{TransactionID: 8, Payload: java.None[[]byte]()},
		&LoginAcknowledgedPacket{},
		&LoginCookieResponsePacket{Key: "adamant:token", Payload: java.Some([]byte("secret"))},
		&LoginCookieResponsePacket{Key: "adamant:token", Payload: java.None[[]byte]()},
	}
	for _, p := range packets {
		assertPacketRT(t, p)
	}
}

func TestConfigPackets(t *testing.T) {
	nbtComp := map[string]any{"text": "hello", "color": "gold"}
	packets := []Packet{
		&ConfigCookieRequestPacket{Key: "minecraft:cookie"},
		&ConfigCustomPayloadS2CPacket{Channel: "minecraft:brand", Data: []byte("adamant")},
		&ConfigDisconnectPacket{Reason: "shutdown"},
		&ConfigFinishPacket{},
		&ConfigKeepAliveS2CPacket{KeepAliveID: -9876543210},
		&ConfigPingPacket{PingID: 42},
		&ConfigResetChatPacket{},
		&ConfigRegistryDataPacket{
			Registry: "minecraft:dimension_type",
			Entries: []PackedRegistryEntry{
				{ID: "minecraft:overworld", Data: java.Some[any](map[string]any{"height": int32(384), "min_y": int32(-64)})},
				{ID: "minecraft:the_nether", Data: java.None[any]()},
			},
		},
		&ConfigResourcePackPopPacket{PackID: java.Some(testUUID(3))},
		&ConfigResourcePackPopPacket{PackID: java.None[[16]byte]()},
		&ConfigResourcePackPushPacket{PackID: testUUID(4), URL: "https://example.com/p.zip", Hash: "0123456789abcdef0123456789abcdef01234567", Required: true, Prompt: java.Some[any](nbtComp)},
		&ConfigPostEffectsPacket{Effects: []string{"adamant:vignette"}},
		&ConfigStoreCookiePacket{Key: "adamant:session", Payload: []byte{1, 2, 3}},
		&ConfigTransferPacket{Host: "play.example.com", Port: 25566},
		&ConfigUpdateEnabledFeaturesPacket{Features: []string{"minecraft:vanilla"}},
		&ConfigUpdateTagsPacket{Registries: []RegistryTags{{Registry: "minecraft:block", Tags: []TagEntry{{Name: "minecraft:mineable/pickaxe", IDs: []int32{1, 2, 3}}}}}},
		&ConfigSelectKnownPacksS2CPacket{Packs: []KnownPack{{Namespace: "minecraft", ID: "core", Version: "26.3"}}},
		&ConfigCustomReportDetailsPacket{Details: []ReportDetail{{Title: "Server", Description: "Adamant"}}},
		&ConfigServerLinksPacket{Links: []ServerLink{
			{KnownType: 0, URL: "https://bugs.example.com"},
			{CustomLabel: java.Some[any]("Website"), URL: "https://example.com"},
		}},
		&ConfigClearDialogPacket{},
		&ConfigShowDialogPacket{Dialog: map[string]any{"type": "minecraft:notice", "title": "Rules"}},
		&ConfigCodeOfConductPacket{CodeOfConduct: "Be kind."},
		&ConfigClientInformationPacket{Language: "en_us", ViewDistance: 12, ChatVisibility: 0, ChatColors: true, ModelCustomisation: 0x7F, MainHand: ArmRight, TextFilteringEnabled: false, AllowsListing: true, ParticleStatus: 1},
		&ConfigCookieResponsePacket{Key: "minecraft:cookie", Payload: java.Some([]byte{9, 9})},
		&ConfigCustomPayloadC2SPacket{Channel: "minecraft:brand", Data: []byte("vanilla")},
		&ConfigFinishAckPacket{},
		&ConfigKeepAliveC2SPacket{KeepAliveID: 55},
		&ConfigPongPacket{PongID: 42},
		&ConfigResourcePackPacket{PackID: testUUID(4), Action: 3},
		&ConfigSelectKnownPacksC2SPacket{Packs: []KnownPack{{Namespace: "minecraft", ID: "core", Version: "26.3"}}},
		&ConfigCustomClickActionPacket{ActionID: "adamant:agree", Payload: java.Some[any](map[string]any{"ok": byte(1)})},
		&ConfigAcceptCodeOfConductPacket{},
	}
	for _, p := range packets {
		assertPacketRT(t, p)
	}
}

func TestChunksAndPalettedContainers(t *testing.T) {
	// Verify SimpleBitStorage never spans 64-bit word boundaries (5 bpe = 12 values/word, 4 unused bits/word).
	indices := make([]int32, chunkSectionEntries)
	for i := range indices {
		indices[i] = int32(i % 27)
	}
	words := PackPalettedIndices(indices, 5)
	if wantWords := (chunkSectionEntries + 11) / 12; len(words) != wantWords {
		t.Fatalf("5-bpe word count = %d, want %d", len(words), wantWords)
	}
	if unpacked := UnpackPalettedIndices(words, 5, chunkSectionEntries); !reflect.DeepEqual(unpacked, indices) {
		t.Fatalf("Pack/UnpackPalettedIndices mismatch")
	}

	// Verify LevelChunkSection encodes 4-byte header (BlockCount + FluidCount) and NO long-array length prefix.
	globalWords := PackPalettedIndices(indices, 16) // 4096 / 4 = 1024 words
	sec := LevelChunkSection{
		BlockCount: 320,
		FluidCount: 14,
		States:     PalettedContainer{BitsPerEntry: 16, Data: globalWords},
		Biomes:     NewSinglePalettedContainer(5),
	}
	secBytes, err := EncodeChunkSections([]LevelChunkSection{sec})
	if err != nil {
		t.Fatalf("EncodeChunkSections: %v", err)
	}
	// Exact size: 2(block) + 2(fluid) + 1(states bpe=16) + 1024*8(states words) + 1(biomes bpe=0) + 1(biome varint 5) = 8199 bytes.
	if len(secBytes) != 8199 {
		t.Fatalf("section byte length = %d, want 8199 (check missing/extra length prefix or fluidCount)", len(secBytes))
	}
	decodedSecs, err := DecodeChunkSections(secBytes, 1)
	if err != nil || !reflect.DeepEqual(decodedSecs, []LevelChunkSection{sec}) {
		t.Fatalf("DecodeChunkSections err=%v got=%#v", err, decodedSecs)
	}

	// Verify 4-bit linear palette encoding.
	lin := LevelChunkSection{
		BlockCount: 1,
		FluidCount: 0,
		States: PalettedContainer{
			BitsPerEntry: 4,
			Palette:      []int32{0, 12},
			Data:         PackPalettedIndices(make([]int32, chunkSectionEntries), 4),
		},
		Biomes: PalettedContainer{
			BitsPerEntry: 1,
			Palette:      []int32{1, 2},
			Data:         PackPalettedIndices(make([]int32, biomeSectionEntries), 1),
		},
	}
	linBytes, err := EncodeChunkSections([]LevelChunkSection{lin})
	if err != nil {
		t.Fatalf("EncodeChunkSections(linear): %v", err)
	}
	if dec, err := DecodeChunkSections(linBytes, 1); err != nil || !reflect.DeepEqual(dec, []LevelChunkSection{lin}) {
		t.Fatalf("DecodeChunkSections(linear) err=%v", err)
	}

	// Verify 26.4+ (v778/v779) 4096-entry per-block biome section container (1-bit linear and 6-bit hashmap).
	biomeIndices := make([]int32, chunkSectionEntries)
	biomePalette := make([]int32, 40)
	for i := range biomePalette {
		biomePalette[i] = int32(i + 3)
	}
	for i := range biomeIndices {
		biomeIndices[i] = int32(i % len(biomePalette))
	}
	sec264 := LevelChunkSection{
		BlockCount: 12,
		FluidCount: 1,
		States:     NewSinglePalettedContainer(0),
		Biomes: PalettedContainer{
			BitsPerEntry: 6,
			Palette:      biomePalette,
			Data:         PackPalettedIndices(biomeIndices, 6),
		},
	}
	sec264Bytes, err := EncodeChunkSectionsWith([]LevelChunkSection{sec264}, true)
	if err != nil {
		t.Fatalf("EncodeChunkSectionsWith(26.4): %v", err)
	}
	dec264, err := DecodeChunkSectionsWith(sec264Bytes, 1, true)
	if err != nil || !reflect.DeepEqual(dec264, []LevelChunkSection{sec264}) {
		t.Fatalf("DecodeChunkSectionsWith(26.4) err=%v got=%#v", err, dec264)
	}
	// Decoding 26.4 4096-entry multi-biome data with 26.3 64-entry layout must reject trailing bytes.
	if _, err := DecodeChunkSectionsWith(sec264Bytes, 1, false); err == nil {
		t.Fatal("expected 26.3 decoder to reject 26.4 4096-entry multi-biome section")
	}

	heights := make([]int32, 256)
	heights[0], heights[255] = 64, 384
	hmWords := PackHeightmapValues(heights, 384)
	sky := bytes.Repeat([]byte{0xFF}, lightSectionBytes)
	packets := []Packet{
		&PlayS2CLevelChunkWithLightPacket{
			X: -3, Z: 7,
			ChunkData: ChunkData{
				Heightmaps:    []HeightmapEntry{{TypeID: HeightmapMotionBlocking, Data: hmWords}},
				Data:          secBytes,
				BlockEntities: []BlockEntityInfo{{PackedXZ: PackBlockEntityXZ(15, 2), Y: 64, TypeID: 1, Tag: map[string]any{"CustomName": "Chest"}}},
			},
			LightData: LightData{
				SkyYMask:      []int64{0x3},
				BlockYMask:    []int64{0x1},
				EmptySkyMask:  nil,
				EmptyBlockMsk: []int64{0x2},
				SkyUpdates:    [][]byte{sky, sky},
				BlockUpdates:  [][]byte{bytes.Repeat([]byte{0xEE}, lightSectionBytes)},
			},
		},
		&PlayS2CLightUpdatePacket{X: 1, Z: -2, LightData: LightData{SkyYMask: []int64{1}, SkyUpdates: [][]byte{sky}}},
		&PlayS2CForgetLevelChunkPacket{Pos: ChunkPos{-3, 7}},
		&PlayS2CChunkBatchStartPacket{},
		&PlayS2CChunkBatchFinishedPacket{BatchSize: 16},
		&PlayS2CChunksBiomesPacket{Chunks: []ChunkBiomeData{{Pos: ChunkPos{2, 3}, Buffer: []byte{0, 1}}}},
		&PlayS2CSetChunkCacheCenterPacket{X: -3, Z: 7},
		&PlayS2CSetChunkCacheRadiusPacket{Radius: 12},
		&PlayS2CSetSimulationDistancePacket{SimulationDistance: 10},
		&PlayS2CBlockUpdatePacket{Pos: java.Position{X: 10, Y: 64, Z: -20}, BlockState: 9},
		&PlayS2CSectionBlocksUpdatePacket{
			SectionPos: SectionPos{-1, 4, 2},
			Blocks: []SectionBlockEntry{
				{LocalPos: PackSectionLocalPos(3, 15, 7), BlockState: 1234},
				{LocalPos: PackSectionLocalPos(0, 0, 15), BlockState: 5},
			},
		},
		&PlayS2CBlockChangedAckPacket{Sequence: 99},
		&PlayS2CBlockDestructionPacket{EntityID: 42, Pos: java.Position{X: 1, Y: 2, Z: 3}, Progress: 7},
		&PlayS2CBlockEntityDataPacket{Pos: java.Position{X: 1, Y: 2, Z: 3}, TypeID: 3, Tag: map[string]any{"id": "minecraft:sign"}},
		&PlayS2CBlockEventPacket{Pos: java.Position{X: 1, Y: 2, Z: 3}, B0: 1, B1: 2, BlockID: 154},
		&PlayS2CLevelEventPacket{Type: 1010, Pos: java.Position{X: 1, Y: 2, Z: 3}, Data: 42, GlobalEvent: true},
	}
	for _, p := range packets {
		assertPacketRT(t, p)
	}
	if x, z := UnpackBlockEntityXZ(PackBlockEntityXZ(13, 9)); x != 13 || z != 9 {
		t.Fatalf("Pack/UnpackBlockEntityXZ = (%d,%d), want (13,9)", x, z)
	}
	if lx, ly, lz := UnpackSectionLocalPos(PackSectionLocalPos(11, 14, 2)); lx != 11 || ly != 14 || lz != 2 {
		t.Fatalf("Pack/UnpackSectionLocalPos = (%d,%d,%d), want (11,14,2)", lx, ly, lz)
	}
}

func sampleRichItem() ItemStack {
	return ItemStack{
		Count:  1,
		ItemID: 850,
		Patch: DataComponentPatch{
			Added: []DataComponent{
				{TypeID: ComponentMaxDamage, Value: int32(1561)},
				{TypeID: ComponentDamage, Value: int32(12)},
				{TypeID: ComponentUnbreakable, Value: struct{}{}},
				{TypeID: ComponentCustomName, Value: "Excalibur"},
				{TypeID: ComponentItemName, Value: map[string]any{"text": "Blade"}},
				{TypeID: ComponentLore, Value: []any{"Line 1", map[string]any{"text": "Line 2"}}},
				{TypeID: ComponentEnchantments, Value: []EnchantmentEntry{{ID: 9, Level: 5}, {ID: 17, Level: 3}}},
				{TypeID: ComponentTooltipDisplay, Value: TooltipDisplay{HideTooltip: false, HiddenComponents: []int32{ComponentEnchantments}}},
				{TypeID: ComponentStoredEnchantments, Value: []EnchantmentEntry{{ID: 1, Level: 2}}},
				{TypeID: ComponentDyedColor, Value: int32(0xFF00AA)},
				{TypeID: ComponentMapID, Value: int32(7)},
				{TypeID: ComponentPotionContents, Value: PotionContents{
					Potion:      java.Some[int32](5),
					CustomColor: java.Some[int32](0x112233),
					CustomEffects: []MobEffectInstance{{
						EffectID: 1,
						Details: MobEffectDetails{
							Amplifier: 1, Duration: 200, Ambient: true, ShowParticles: true, ShowIcon: true,
							Hidden: &MobEffectDetails{Amplifier: 0, Duration: 400, ShowParticles: false, ShowIcon: false},
						},
					}},
					CustomName: java.Some("Elixir"),
				}},
			},
			Removed: []int32{25, 31},
		},
	}
}

func TestItemsParticlesAndEntityData(t *testing.T) {
	rich := sampleRichItem()
	packets := []Packet{
		&PlayS2CContainerSetContentPacket{ContainerID: 0, StateID: 5, Items: []ItemStack{{}, rich, {Count: 64, ItemID: 1}}, CarriedItem: ItemStack{}},
		&PlayS2CContainerSetSlotPacket{ContainerID: 0, StateID: 6, Slot: 36, Item: rich},
		&PlayS2CSetCursorItemPacket{Contents: rich},
		&PlayS2CSetPlayerInventoryPacket{Slot: 8, Contents: ItemStack{Count: 16, ItemID: 20}},
		&PlayS2CMerchantOffersPacket{
			ContainerID: 2,
			Offers: []MerchantOffer{{
				CostA:            ItemCost{ItemID: 100, Count: 5, Components: []DataComponent{{TypeID: ComponentDamage, Value: int32(1)}}},
				Result:           rich,
				CostB:            java.Some(ItemCost{ItemID: 101, Count: 1}),
				OutOfStock:       false,
				Uses:             1,
				MaxUses:          12,
				XP:               10,
				SpecialPriceDiff: -1,
				PriceMultiplier:  0.05,
				Demand:           2,
			}},
			VillagerLevel: 3, VillagerXP: 150, ShowProgress: true, CanRestock: true,
		},
		&PlayS2CSetEntityDataPacket{
			EntityID: 1001,
			Items: []EntityDataEntry{
				{Index: 0, Serializer: SerByte, Value: byte(0x20)},
				{Index: 1, Serializer: SerInt, Value: int32(300)},
				{Index: 2, Serializer: SerOptionalComponent, Value: java.Some[any]("Herobrine")},
				{Index: 3, Serializer: SerBoolean, Value: true},
				{Index: 6, Serializer: SerPose, Value: PoseCrouching},
				{Index: 8, Serializer: SerItemStack, Value: rich},
				{Index: 9, Serializer: SerLong, Value: int64(9999999)},
				{Index: 10, Serializer: SerFloat, Value: float32(20.0)},
				{Index: 11, Serializer: SerString, Value: "meta"},
				{Index: 12, Serializer: SerComponent, Value: map[string]any{"text": "Name"}},
				{Index: 13, Serializer: SerRotations, Value: Vec3f{1, 2, 3}},
				{Index: 14, Serializer: SerBlockPos, Value: java.Position{X: 1, Y: -64, Z: 2}},
				{Index: 15, Serializer: SerOptionalBlockPos, Value: java.Some(java.Position{X: 5, Y: 70, Z: -9})},
				{Index: 16, Serializer: SerDirection, Value: int32(3)},
				{Index: 17, Serializer: SerOptionalLivingEntityRef, Value: java.Some(testUUID(11))},
				{Index: 18, Serializer: SerBlockState, Value: int32(42)},
				{Index: 19, Serializer: SerOptionalBlockState, Value: java.None[int32]()},
				{Index: 20, Serializer: SerParticle, Value: ParticleOptions{TypeID: 57, Item: ItemStack{ItemID: 10, Count: 1, Patch: DataComponentPatch{Added: []DataComponent{{TypeID: ComponentCustomName, Value: "Frag"}}}}}},
				{Index: 21, Serializer: SerParticles, Value: []ParticleOptions{{TypeID: 0}, {TypeID: 7, WaterBlocks: 4}, {TypeID: 8, WaterBlocks: 2, BurstImpulseBase: 1.5}, {TypeID: 21, Color: 0xFF0000, Scale: 1.25}, {TypeID: 22, Color: 1, ToColor: 2, Scale: 0.5}, {TypeID: 23, Color: 0x00FF00, Power: 1.0}, {TypeID: 58, VibrationPosType: 0, VibrationPos: java.Position{X: 1, Y: 2, Z: 3}, ArrivalInTicks: 20}, {TypeID: 59, TrailTarget: Vec3{1, 2, 3}, Color: 0xFFFFFF, TrailDuration: 15}, {TypeID: 115, Delay: 10}}},
				{Index: 22, Serializer: SerVillagerData, Value: EntityVillagerData{TypeID: 2, ProfessionID: 5, Level: 4}},
				{Index: 23, Serializer: SerOptionalUnsignedInt, Value: java.Some[int32](9)},
				{Index: 24, Serializer: SerCatVariant, Value: int32(3)},
				{Index: 25, Serializer: SerOptionalGlobalPos, Value: java.Some(GlobalPos{Dimension: "minecraft:overworld", Pos: java.Position{X: 0, Y: 64, Z: 0}})},
				{Index: 26, Serializer: SerPaintingVariant, Value: PaintingVariantHolder{HasDirect: true, Direct: PaintingVariant{Width: 2, Height: 2, AssetID: "minecraft:kebab", Title: java.Some[any]("Kebab"), Author: java.None[any]()}}},
				{Index: 27, Serializer: SerVector3, Value: Vec3f{0.1, 0.2, 0.3}},
				{Index: 28, Serializer: SerQuaternion, Value: Quaternion{0, 0, 0, 1}},
				{Index: 29, Serializer: SerResolvableProfile, Value: ResolvableProfile{HasStatic: false, DynamicName: java.Some("Player1"), DynamicProps: []ProfileProperty{{Name: "textures", Value: "abc"}}, SkinPatch: PlayerSkinPatch{Cape: java.Some("minecraft:entity/cape"), Slim: java.Some(true)}}},
				{Index: 30, Serializer: SerHumanoidArm, Value: ArmRight},
				{Index: 31, Serializer: SerDyeColor, Value: int32(14)},
			},
		},
		&PlayC2SSetCreativeModeSlotPacket{
			SlotNum: 36,
			Item: ItemStack{
				Count: 1, ItemID: 42,
				Patch: DataComponentPatch{
					Added: []DataComponent{
						{TypeID: ComponentDamage, Value: int32(4)},
						{TypeID: 99, Raw: []byte{0xDE, 0xAD, 0xBE, 0xEF}},
					},
				},
			},
		},
	}
	for _, p := range packets {
		assertPacketRT(t, p)
	}
}

func TestPlayS2CAllFamilies(t *testing.T) {
	spawn := CommonPlayerSpawnInfo{
		DimensionTypeID:   0,
		Dimension:         "minecraft:overworld",
		HashedSeed:        112233445566,
		GameType:          GameTypeCreative,
		PreviousGameType:  java.Some(GameTypeSurvival),
		IsDebug:           false,
		IsFlat:            true,
		LastDeathLocation: java.Some(GlobalPos{Dimension: "minecraft:overworld", Pos: java.Position{X: 1, Y: 64, Z: -1}}),
		PortalCooldown:    5,
		SeaLevel:          63,
	}
	comp := map[string]any{"text": "Hello"}
	lossyPackets := []Packet{
		&PlayS2CAddEntityPacket{EntityID: 500, UUID: testUUID(5), TypeID: 149, Pos: Vec3{10.5, 65, -4.2}, Movement: Vec3{0.1, 0.5, -0.2}, XRot: 45, YRot: 90, YHeadRot: 180, Data: 1},
		&PlayS2CMoveEntityRotPacket{EntityID: 500, OnGround: true, YRot: 270, XRot: 15},
		&PlayS2CSetEntityMotionPacket{EntityID: 500, Movement: Vec3{0.2, 0.8, -0.4}},
	}
	for _, p := range lossyPackets {
		assertLossyPacketRT(t, p)
	}
	packets := []Packet{
		&PlayS2CBundleDelimiterPacket{},
		&PlayS2CLoginPacket{PlayerID: 77, Hardcore: false, Levels: []string{"minecraft:overworld", "minecraft:the_nether"}, MaxPlayers: 20, ChunkRadius: 10, SimulationDistance: 8, ReducedDebugInfo: false, ShowDeathScreen: true, DoLimitedCrafting: false, CommonPlayerSpawnInfo: spawn, OnlineMode: true, EnforcesSecureChat: true},
		&PlayS2CRespawnPacket{CommonPlayerSpawnInfo: spawn, DataToKeep: 3},
		&PlayS2CChangeDifficultyPacket{Difficulty: 2, Locked: true},
		&PlayS2CPlayerPositionPacket{TeleportID: 5, Change: PositionMoveRotation{Pos: Vec3{1, 64, 2}, Delta: Vec3{0, -0.1, 0}, Yaw: 90, Pitch: -15}, Relatives: RelativeX | RelativeYRot},
		&PlayS2CPlayerRotationPacket{YRot: 45, RelativeY: true, XRot: -10, RelativeX: false},
		&PlayS2CPlayerAbilitiesPacket{Flags: 0x07, FlyingSpeed: 0.05, WalkingSpeed: 0.1},
		&PlayS2CSetDefaultSpawnPositionPacket{RespawnData: GlobalPos{Dimension: "minecraft:overworld", Pos: java.Position{X: 0, Y: 70, Z: 0}}, Yaw: 180, Pitch: 0},
		&PlayS2CSetTimePacket{GameTime: 24000, ClockStates: []ClockNetworkState{{ClockID: 0, TotalTicks: 6000, PartialTick: 0.25, Rate: 1.0}}},
		&PlayS2CSetHealthPacket{Health: 20, Food: 20, Saturation: 5},
		&PlayS2CSetExperiencePacket{Progress: 0.5, ExperienceLevel: 30, TotalExperience: 1395},
		&PlayS2CSetHeldSlotPacket{Slot: 4},
		&PlayS2CRemoveEntitiesPacket{EntityIDs: []int32{500, 501}},
		&PlayS2CMoveEntityPosPacket{EntityID: 500, Delta: VecDelta{XA: 400, YA: -100, ZA: 200}, OnGround: true},
		&PlayS2CMoveEntityPosRotPacket{EntityID: 500, Delta: VecDelta{Steps: []VecDeltaStep{{Ticks: 2, XA: 10, YA: 20, ZA: 30}}}, OnGround: false, YRot: 45, XRot: 315},
		&PlayS2CTeleportEntityPacket{EntityID: 500, Change: PositionMoveRotation{Pos: Vec3{5, 64, 5}, Yaw: 0, Pitch: 0}, Relatives: 0, OnGround: false},
		&PlayS2CEntityPositionSyncPacket{EntityID: 500, Position: PositionPath{Type: 1, EndPosition: Vec3{3, 4, 5}, Steps: []PositionStep{{Pos: Vec3{1, 2, 3}, TickOffset: 2}, {Pos: Vec3{3, 4, 5}, TickOffset: 4}}}, YRot: 90, XRot: 0, OnGround: true},
		&PlayS2CRotateHeadPacket{EntityID: 500, YHeadRot: 135},
		&PlayS2CSetEquipmentPacket{EntityID: 500, Slots: []EquipmentEntry{{Slot: EquipmentMainHand, Item: ItemStack{Count: 1, ItemID: 50}}, {Slot: EquipmentHead, Item: ItemStack{}}}},
		&PlayS2CSetEntityLinkPacket{SourceID: 500, DestID: 501},
		&PlayS2CSetPassengersPacket{VehicleID: 501, Passengers: []int32{77, 500}},
		&PlayS2CMoveVehiclePacket{PosRot: PositionAndRotation{Pos: Vec3{12.5, 63.0, -4.25}, Yaw: 90, Pitch: 0}},
		&PlayS2CUpdateAttributesPacket{EntityID: 77, Attributes: []AttributeSnapshot{{AttributeID: 0, Base: 20.0, Modifiers: []AttributeModifier{{ID: "minecraft:boost", Amount: 4.0, Operation: 0}}}}},
		&PlayS2CUpdateMobEffectPacket{EntityID: 77, EffectID: 1, Amplifier: 2, DurationTicks: 600, Flags: 0x07},
		&PlayS2CRemoveMobEffectPacket{EntityID: 77, EffectID: 1},
		&PlayS2CEntityEventPacket{EntityID: 77, EventID: 35},
		&PlayS2CHurtAnimationPacket{EntityID: 77, Yaw: 120},
		&PlayS2CDamageEventPacket{EntityID: 77, SourceTypeID: 3, SourceCauseID: java.Some[int32](500), SourceDirectID: java.None[int32](), SourcePosition: java.Some(Vec3{1, 2, 3})},
		&PlayS2CAnimatePacket{EntityID: 77, Action: 0},
		&PlayS2CSwingAnimationPacket{EntityID: 77, Hand: HandMain, Duration: 6, SwingTypeID: 0},
		&PlayS2CTakeItemEntityPacket{ItemID: 600, PlayerID: 77, Amount: 3},
		&PlayS2CProjectilePowerPacket{EntityID: 601, AccelerationPower: 1.5},
		&PlayS2CPlayerInfoUpdatePacket{
			Actions: PlayerInfoAddPlayer | PlayerInfoInitializeChat | PlayerInfoUpdateGameMode | PlayerInfoUpdateListed | PlayerInfoUpdateLatency | PlayerInfoUpdateDisplayName | PlayerInfoUpdateListOrder | PlayerInfoUpdateHat,
			Entries: []PlayerInfoEntry{{
				ProfileID:   testUUID(6),
				Name:        "Notch",
				Properties:  []ProfileProperty{{Name: "textures", Value: "e30="}},
				ChatSession: java.Some(RemoteChatSessionData{SessionID: testUUID(7), ExpiresAt: 1700000000000, PublicKey: []byte{1, 2, 3}, KeySignature: []byte{4, 5, 6}}),
				GameMode:    GameTypeCreative,
				Listed:      true,
				Latency:     25,
				DisplayName: java.Some[any](comp),
				ListOrder:   1,
				ShowHat:     true,
			}},
		},
		&PlayS2CPlayerInfoRemovePacket{ProfileIDs: [][16]byte{testUUID(6)}},
		&PlayS2COpenScreenPacket{ContainerID: 3, MenuTypeID: 2, Title: "Chest"},
		&PlayS2CMountScreenOpenPacket{ContainerID: 4, InventoryColumns: 5, EntityID: 500},
		&PlayS2CContainerClosePacket{ContainerID: 3},
		&PlayS2CContainerSetDataPacket{ContainerID: 3, IDField: 1, Value: 200},
		&PlayS2COpenBookPacket{Hand: HandOff},
		&PlayS2COpenSignEditorPacket{Pos: java.Position{X: 1, Y: 65, Z: 1}, IsFrontText: true},
		&PlayS2CCooldownPacket{CooldownGroup: "minecraft:ender_pearl", Duration: 20},
		&PlayS2CCommandsPacket{
			Entries: []CommandNodeEntry{
				{Flags: CmdNodeRoot, Children: []int32{1}},
				{Flags: CmdNodeLiteral | CmdFlagExecutable, Children: []int32{2}, Name: "tp"},
				{Flags: CmdNodeArgument | CmdFlagExecutable | CmdFlagCustomSuggestions | CmdFlagRedirect, RedirectNode: 0, Name: "target", Argument: CommandArgumentProperties{ParserID: 6, EntityFlag: 1}, SuggestionsType: "minecraft:all_recipes"},
			},
			RootIndex: 0,
		},
		&PlayS2CCommandSuggestionsPacket{RequestID: 9, Start: 4, Length: 2, Suggestions: []CommandSuggestionEntry{{Text: "Steve", Tooltip: java.Some[any](comp)}}},
		&PlayS2CSystemChatPacket{Content: comp, Overlay: true},
		&PlayS2CDisguisedChatPacket{Message: comp, ChatType: ChatTypeBound{ChatTypeID: 0, Name: "Server"}},
		&PlayS2CPlayerChatPacket{GlobalIndex: 1, Sender: testUUID(6), Index: 0, Signature: java.Some(bytes.Repeat([]byte{0x11}, 256)), BodyContent: "hi", BodyTimestamp: 1700000000000, BodySalt: 999, LastSeen: []MessageSignaturePacked{{ID: 0}, {ID: -1, Signature: bytes.Repeat([]byte{0x22}, 256)}}, UnsignedContent: java.Some[any](comp), FilterMask: FilterMask{Type: 2, Mask: []int64{3}}, ChatType: ChatTypeBound{HasDirect: true, DirectChat: "chat.type.text", DirectChatParams: []int32{0, 1}, DirectChatStyle: map[string]any{"italic": byte(1)}, DirectNarration: "chat.type.text.narrate", DirectNarrParams: []int32{0, 1}, DirectNarrStyle: map[string]any{}, Name: "Alex", TargetName: java.Some[any]("Bob")}},
		&PlayS2CDeleteChatPacket{Signature: MessageSignaturePacked{ID: 3}},
		&PlayS2CCustomChatCompletionsPacket{Action: 0, Entries: []string{"@adamant"}},
		&PlayS2CBossEventPacket{UUID: testUUID(8), Op: BossOpAdd, Name: comp, Progress: 0.75, Color: 4, Overlay: 2, Flags: 0x05},
		&PlayS2CSetObjectivePacket{ObjectiveName: "kills", Method: 0, DisplayName: "Kills", RenderType: 0, NumberFormat: java.Some(NumberFormat{Type: 2, Value: comp})},
		&PlayS2CSetDisplayObjectivePacket{Slot: 1, ObjectiveName: "kills"},
		&PlayS2CSetScorePacket{Owner: "Steve", ObjectiveName: "kills", Score: 12, Display: java.Some[any](comp), NumberFormat: java.Some(NumberFormat{Type: 0})},
		&PlayS2CResetScorePacket{Owner: "Steve", ObjectiveName: java.None[string]()},
		&PlayS2CSetPlayerTeamPacket{Name: "red", Method: 0, Parameters: java.Some(TeamParameters{DisplayName: comp, PlayerPrefix: "[R] ", PlayerSuffix: "", NameTagVisibility: 0, CollisionRule: 0, Color: 12, Options: 3}), Players: []string{"Steve"}},
		&PlayS2CSetPlayerTeamPacket{Name: "none", Method: 2, Parameters: java.Some(TeamParameters{DisplayName: comp, PlayerPrefix: "", PlayerSuffix: "", NameTagVisibility: 0, CollisionRule: 0, Color: -1, Options: 0})},
		&PlayS2CSoundPacket{Sound: SoundEventHolder{HasDirect: true, Location: "minecraft:custom.bell", Range: java.Some[float32](32)}, Source: SoundSourceBlocks, X: 8, Y: 512, Z: -16, Volume: 1, Pitch: 1.1, Seed: 777},
		&PlayS2CSoundEntityPacket{Sound: SoundEventHolder{ID: 15}, Source: SoundSourcePlayers, EntityID: 77, Volume: 0.8, Pitch: 1.0, Seed: 888},
		&PlayS2CStopSoundPacket{Source: java.Some(SoundSourceMusic), Name: java.Some("minecraft:music.menu")},
		&PlayS2CLevelParticlesPacket{Particle: ParticleOptions{TypeID: 15, Power: 1.0}, OverrideLimiter: true, AlwaysShow: true, X: 1, Y: 65, Z: 2, XDist: 0.5, YDist: 0.5, ZDist: 0.5, XMaxSpeed: 0.1, YMaxSpeed: 0.2, ZMaxSpeed: 0.3, Count: 10, RandomizationType: 2},
		&PlayS2CExplodePacket{Center: Vec3{10, 64, 10}, Radius: 4, BlockCount: 24, PlayerKnockback: java.Some(Vec3{1, 2, 1}), ExplosionParticle: ParticleOptions{TypeID: 30}, ExplosionSound: SoundEventHolder{ID: 42}, BlockParticles: []WeightedExplosionParticle{{Particle: ParticleOptions{TypeID: 117}, Scaling: 0.5, Speed: 1.2, Weight: 3}}, PlaySound: true},
		&PlayS2CGameEventPacket{Event: GameEventChangeGameMode, Param: float32(GameTypeCreative)},
		&PlayS2CSetTitleTextPacket{Text: comp},
		&PlayS2CSetSubtitleTextPacket{Text: "Sub"},
		&PlayS2CSetActionBarTextPacket{Text: "Bar"},
		&PlayS2CSetTitlesAnimationPacket{FadeIn: 10, Stay: 70, FadeOut: 20},
		&PlayS2CClearTitlesPacket{ResetTimes: true},
		&PlayS2CTabListPacket{Header: comp, Footer: "Footer"},
		&PlayS2CMapItemDataPacket{MapID: 1, Scale: 2, Locked: true, Decorations: java.Some([]MapDecoration{{Type: 0, X: 10, Y: -10, Rot: 4, Name: java.Some[any](comp)}}), ColorPatch: MapPatch{Width: 2, Height: 2, StartX: 0, StartY: 0, MapColors: []byte{4, 8, 12, 16}}},
		&PlayS2CInitializeBorderPacket{NewCenterX: 0, NewCenterZ: 0, OldSize: 1000, NewSize: 500, LerpTime: 10000, NewAbsoluteMaxSize: 29999984, WarningBlocks: 16, WarningTime: 10},
		&PlayS2CSetBorderCenterPacket{CenterX: 12.5, CenterZ: -45.5},
		&PlayS2CSetBorderLerpSizePacket{OldSize: 100, NewSize: 200, LerpTime: 5000},
		&PlayS2CSetBorderSizePacket{Size: 200},
		&PlayS2CSetBorderWarningDelayPacket{WarningDelay: 15},
		&PlayS2CSetBorderWarningDistancePacket{WarningBlocks: 8},
		&PlayS2CSetCameraPacket{CameraID: 500},
		&PlayS2CServerDataPacket{MOTD: comp, IconBytes: java.Some([]byte{0x89, 'P', 'N', 'G'})},
		&PlayS2CStartConfigurationPacket{},
		&PlayS2CUpdateTagsPacket{Registries: []RegistryTags{{Registry: "minecraft:item", Tags: []TagEntry{{Name: "minecraft:planks", IDs: []int32{25, 26}}}}}},
		&PlayS2CKeepAlivePacket{KeepAliveID: 999},
		&PlayS2CPingPacket{Parameter: -1},
		&PlayS2CPongResponsePacket{Time: 12345},
		&PlayS2CDisconnectPacket{Reason: comp},
		&PlayS2CCustomPayloadPacket{Channel: "adamant:ping", Data: []byte("pong")},
		&PlayS2CResourcePackPopPacket{UUID: java.Some(testUUID(10))},
		&PlayS2CResourcePackPushPacket{UUID: testUUID(10), URL: "https://example.com/r.zip", Hash: "abc", Required: false, Prompt: java.None[any]()},
		&PlayS2CTransferPacket{Host: "hub.example.com", Port: 25565},
		&PlayS2CCookieRequestPacket{Key: "adamant:ck"},
		&PlayS2CStoreCookiePacket{Key: "adamant:ck", Payload: []byte{7, 8}},
		&PlayS2CPlayerLookAtPacket{FromAnchor: 1, X: 1, Y: 64, Z: 1, AtEntity: true, EntityID: 500, ToAnchor: 1},
		&PlayS2CPlayerCombatEndPacket{Duration: 100},
		&PlayS2CPlayerCombatEnterPacket{},
		&PlayS2CPlayerCombatKillPacket{PlayerID: 77, Message: "Slain"},
		&PlayS2CSelectAdvancementsTabPacket{Tab: java.Some("minecraft:story/root")},
		&PlayS2CTickingStatePacket{TickRate: 20.0, IsFrozen: false},
		&PlayS2CTickingStepPacket{TickSteps: 5},
		&PlayS2CLowDiskSpaceWarningPacket{},
		&PlayS2CPostEffectsPacket{Effects: []string{"minecraft:blur"}},
		&PlayS2CCustomReportDetailsPacket{Details: []ReportDetail{{Title: "Tick", Description: "20"}}},
		&PlayS2CServerLinksPacket{Links: []ServerLink{{KnownType: 1, URL: "https://example.com/rules"}}},
		&PlayS2CClearDialogPacket{},
		&PlayS2CShowDialogPacket{Dialog: map[string]any{"title": "Dialog"}},
		&PlayS2CShowDialogPacket{DialogID: java.Some[int32](5)},
	}
	for _, p := range packets {
		assertPacketRT(t, p)
	}
}

func TestPlayC2SAllPackets(t *testing.T) {
	sig := bytes.Repeat([]byte{0x5A}, 256)
	lastSeen := LastSeenUpdate{Offset: 2, Acknowledged: []byte{0x0F, 0x00, 0x01}, Checksum: -3}
	packets := []Packet{
		&PlayC2SAcceptTeleportationPacket{IDField: 5, PosRot: PositionAndRotation{Pos: Vec3{1, 64, 2}, Yaw: 90, Pitch: 0}},
		&PlayC2SAttackPacket{EntityID: 500},
		&PlayC2SBlockEntityTagQueryPacket{TransactionID: 1, Pos: java.Position{X: 1, Y: 64, Z: 2}},
		&PlayC2SChangeDifficultyPacket{Difficulty: 1},
		&PlayC2SChangeGameModePacket{Mode: GameTypeCreative},
		&PlayC2SChatAckPacket{Offset: 4},
		&PlayC2SChatCommandPacket{Command: "say hello"},
		&PlayC2SChatCommandSignedPacket{Command: "msg Alex hi", Timestamp: 1700000000000, Salt: 123, ArgumentSignatures: []ArgumentSignature{{Name: "message", Signature: sig}}, LastSeen: lastSeen},
		&PlayC2SChatPacket{Message: "hello world", Timestamp: 1700000000000, Salt: 456, Signature: java.Some(sig), LastSeen: lastSeen},
		&PlayC2SChatSessionUpdatePacket{ChatSession: RemoteChatSessionData{SessionID: testUUID(12), ExpiresAt: 1700000000000, PublicKey: []byte{1, 2, 3}, KeySignature: []byte{4, 5}}},
		&PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 8.5},
		&PlayC2SClientCommandPacket{Action: ClientCmdPerformRespawn},
		&PlayC2SClientTickEndPacket{},
		&PlayC2SClientInformationPacket{ConfigClientInformationPacket: ConfigClientInformationPacket{Language: "en_us", ViewDistance: 16, ChatVisibility: 0, ChatColors: true, ModelCustomisation: 0x7F, MainHand: ArmRight, TextFilteringEnabled: false, AllowsListing: true, ParticleStatus: 0}},
		&PlayC2SCommandSuggestionPacket{TransactionID: 11, Command: "/tp @"},
		&PlayC2SConfigurationAcknowledgedPacket{},
		&PlayC2SContainerButtonClickPacket{ContainerID: 3, ButtonID: 1},
		&PlayC2SContainerClickPacket{
			ContainerID: 0, StateID: 12, SlotNum: 36, ButtonNum: 0, ContainerIn: ContainerInputPickup,
			ChangedSlots: []ChangedSlotHash{{Slot: 36, Item: HashedStack{Present: true, ItemID: 1, Count: 64, Added: []HashedComponent{{TypeID: ComponentDamage, CRC32C: -123456}}, Removed: []int32{4}}}},
			CarriedItem:  HashedStack{Present: false},
		},
		&PlayC2SContainerClosePacket{ContainerID: 3},
		&PlayC2SContainerSlotStateChangedPacket{SlotID: 2, ContainerID: 5, NewState: true},
		&PlayC2SCookieResponsePacket{Key: "adamant:ck", Payload: java.Some([]byte{1, 2, 3})},
		&PlayC2SCustomPayloadPacket{Channel: "minecraft:brand", Data: []byte("vanilla")},
		&PlayC2SEditBookPacket{Slot: 0, Pages: []string{"p1", "p2"}, Title: java.Some("Notes")},
		&PlayC2SEntityTagQueryPacket{TransactionID: 2, EntityID: 500},
		&PlayC2SKeepAlivePacket{KeepAliveID: 999},
		&PlayC2SLockDifficultyPacket{Locked: true},
		&PlayC2SMovePlayerPosPacket{X: 1, Y: 64, Z: 2, Flags: MoveFlagOnGround},
		&PlayC2SMovePlayerPosRotPacket{X: 1, Y: 64, Z: 2, YRot: 90, XRot: 10, Flags: MoveFlagOnGround | MoveFlagHorizontalCollision},
		&PlayC2SMovePlayerRotPacket{YRot: 180, XRot: -20, Flags: 0},
		&PlayC2SMovePlayerStatusOnlyPacket{Flags: MoveFlagOnGround},
		&PlayC2SMoveVehiclePacket{PosRot: PositionAndRotation{Pos: Vec3{10, 64, 10}, Yaw: 45, Pitch: 0}, OnGround: true},
		&PlayC2SPaddleBoatPacket{Left: true, Right: false},
		&PlayC2SPickItemFromBlockPacket{Pos: java.Position{X: 5, Y: 63, Z: -5}, IncludeData: true},
		&PlayC2SPickItemFromEntityPacket{EntityID: 500, IncludeData: false},
		&PlayC2SPingRequestPacket{Time: 12345},
		&PlayC2SPlayerAbilitiesPacket{Flags: 0x02},
		&PlayC2SPlayerActionPacket{Action: ActionStartDestroyBlock, Pos: java.Position{X: 3, Y: 64, Z: 3}, Direction: 1, Sequence: 4},
		&PlayC2SPlayerCommandPacket{EntityID: 77, Action: CmdStartSprinting, Data: 0},
		&PlayC2SPlayerInputPacket{Flags: InputForward | InputJump | InputSprint},
		&PlayC2SPlayerLoadedPacket{},
		&PlayC2SPongPacket{Parameter: -1},
		&PlayC2SPunchPacket{},
		&PlayC2SRenameItemPacket{Name: "Sword"},
		&PlayC2SResourcePackPacket{UUID: testUUID(10), Action: 0},
		&PlayC2SSeenAdvancementsPacket{Action: 0, Tab: "minecraft:nether/root"},
		&PlayC2SSeenAdvancementsPacket{Action: 1},
		&PlayC2SSelectTradePacket{Item: 2},
		&PlayC2SSetBeaconPacket{Primary: java.Some[int32](0), Secondary: java.None[int32]()},
		&PlayC2SSetCarriedItemPacket{Slot: 3},
		&PlayC2SSetCreativeModeSlotPacket{SlotNum: 36, Item: ItemStack{Count: 1, ItemID: 1}},
		&PlayC2SSignUpdatePacket{Pos: java.Position{X: 1, Y: 65, Z: 1}, Lines: [4]string{"a", "b", "c", "d"}, Slot: SignSlotFront},
		&PlayC2STeleportToEntityPacket{UUID: testUUID(6)},
		&PlayC2SUseItemOnPacket{Hand: HandMain, Hit: BlockHitResult{Pos: java.Position{X: 1, Y: 63, Z: 1}, Direction: 1, CursorX: 0.5, CursorY: 1.0, CursorZ: 0.5, Inside: false, WorldBorderHit: true}, Sequence: 8},
		&PlayC2SUseItemPacket{Hand: HandOff, Sequence: 9, YRot: 90, XRot: -45},
		&PlayC2SCustomClickActionPacket{ActionID: "adamant:btn", Payload: java.None[any]()},
	}
	for _, p := range packets {
		assertPacketRT(t, p)
	}
	assertLossyPacketRT(t, &PlayC2SInteractPacket{EntityID: 500, Hand: HandMain, Location: Vec3{0.2, 1.4, -0.3}, UsingSecondaryAction: true})
}

func TestWireFormatGoldenBytes(t *testing.T) {
	// 1. PlayS2CMoveEntityRotPacket writes onGround bool BEFORE yRot and xRot.
	var w java.Writer
	(&PlayS2CMoveEntityRotPacket{EntityID: 5, OnGround: true, YRot: 90, XRot: 180}).Encode(&w)
	wantRot := []byte{0x05, 0x01, 0x40, 0x80}
	if !bytes.Equal(w.B, wantRot) {
		t.Fatalf("MoveEntityRot = %x, want %x", w.B, wantRot)
	}

	// 2. PlayS2CAddEntityPacket writes LpVec3(0) == 0x00 and XRot (pitch) BEFORE YRot (yaw).
	w.Reset()
	(&PlayS2CAddEntityPacket{
		EntityID: 1, UUID: testUUID(0), TypeID: 2, Pos: Vec3{0, 0, 0},
		Movement: Vec3{}, XRot: 90, YRot: 180, YHeadRot: 270, Data: 7,
	}).Encode(&w)
	// Offset: varint(1)[1] + uuid[16] + varint(2)[1] + pos[24] = 42, followed by lpVec3(0x00), xRot(0x40), yRot(0x80), yHead(0xc0), data(0x07).
	if tail := w.B[42:]; !bytes.Equal(tail, []byte{0x00, 0x40, 0x80, 0xc0, 0x07}) {
		t.Fatalf("AddEntity tail = %x, want 004080c007", tail)
	}

	// 3. PlayS2CSetEquipmentPacket uses 0x80 continuation bit on all entries except the last.
	w.Reset()
	(&PlayS2CSetEquipmentPacket{
		EntityID: 9,
		Slots:    []EquipmentEntry{{Slot: EquipmentMainHand, Item: ItemStack{}}, {Slot: EquipmentHead, Item: ItemStack{}}},
	}).Encode(&w)
	wantEq := []byte{0x09, 0x80 | EquipmentMainHand, 0x00, EquipmentHead, 0x00}
	if !bytes.Equal(w.B, wantEq) {
		t.Fatalf("SetEquipment = %x, want %x", w.B, wantEq)
	}

	// 4. PlayS2CDamageEventPacket encodes absent SourceCauseID/SourceDirectID as 0 and present IDs as id+1.
	w.Reset()
	(&PlayS2CDamageEventPacket{
		EntityID: 10, SourceTypeID: 2, SourceCauseID: java.Some[int32](0), SourceDirectID: java.None[int32](),
	}).Encode(&w)
	wantDmg := []byte{0x0a, 0x02, 0x01, 0x00, 0x00}
	if !bytes.Equal(w.B, wantDmg) {
		t.Fatalf("DamageEvent = %x, want %x", w.B, wantDmg)
	}

	// 5. PlayC2SUseItemOnPacket appends Inside and WorldBorderHit booleans.
	w.Reset()
	(&PlayC2SUseItemOnPacket{
		Hand: HandMain, Hit: BlockHitResult{Pos: java.Position{}, Direction: 1, Inside: false, WorldBorderHit: true}, Sequence: 3,
	}).Encode(&w)
	// hand(0x00) + pos(8 bytes) + dir(0x01) + 3*float32(12 bytes) + inside(0x00) + worldBorderHit(0x01) + seq(0x03).
	if len(w.B) != 25 || !bytes.Equal(w.B[22:], []byte{0x00, 0x01, 0x03}) {
		t.Fatalf("UseItemOn tail/len = %x (len=%d)", w.B, len(w.B))
	}
}

func TestWireConnIntegration(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	a := java.NewConn(c1)
	b := java.NewConn(c2)
	a.SetCompression(16)
	b.SetCompression(16)

	want := &PlayS2CSetExperiencePacket{Progress: 0.75, ExperienceLevel: 42, TotalExperience: 3150}
	errCh := make(chan error, 1)
	go func() {
		errCh <- WritePacket(a, want)
	}()

	id, body, err := b.ReadPacket()
	if err != nil {
		t.Fatalf("ReadPacket: %v", err)
	}
	if sendErr := <-errCh; sendErr != nil {
		t.Fatalf("WritePacket: %v", sendErr)
	}
	if id != PlayS2CSetExperience {
		t.Fatalf("packet id = 0x%02X, want 0x%02X", id, PlayS2CSetExperience)
	}
	var got PlayS2CSetExperiencePacket
	r := java.NewReader(body)
	got.Decode(r)
	if r.Err() != nil || r.Len() != 0 || got != *want {
		t.Fatalf("wire Conn round-trip failed: got=%+v want=%+v err=%v rem=%d", got, *want, r.Err(), r.Len())
	}

	// Verify exact field order on SetExperience wire bytes: Float32(0.75), VarInt(42), VarInt(3150).
	var w java.Writer
	w.Float32(0.75)
	w.VarInt(42)
	w.VarInt(3150)
	if !bytes.Equal(body, w.B) {
		t.Fatalf("SetExperience wire bytes = %x, want %x", body, w.B)
	}
}

func TestCustomClickActionWireNoBoolPrefix(t *testing.T) {
	empty := &PlayC2SCustomClickActionPacket{ActionID: "adamant:none", Payload: java.None[any]()}
	var w java.Writer
	empty.Encode(&w)
	// Exact wire: String("adamant:none"), ByteArray([0x00 TAG_End]) with NO leading boolean.
	want := java.AppendString(nil, "adamant:none")
	want = append(want, 0x01, 0x00)
	if !bytes.Equal(w.B, want) {
		t.Fatalf("CustomClickAction empty bytes = %x, want %x", w.B, want)
	}
	assertPacketRT(t, empty)

	// Reject oversized custom payload (> 32767 bytes).
	r := java.NewReader(append(java.AppendString(nil, "mc:brand"), make([]byte, 32768)...))
	var cp PlayC2SCustomPayloadPacket
	cp.Decode(r)
	if r.Err() == nil {
		t.Fatal("expected error on oversized PlayC2SCustomPayload")
	}

	// PackHeightmapValues bit width for worldHeight=255 should be 8 bits (256 * 8 / 64 = 32 longs).
	if got := PackHeightmapValues(make([]int32, 256), 255); len(got) != 32 {
		t.Fatalf("heightmap 255 word count = %d, want 32 (8 bpe)", len(got))
	}
}

func TestHardeningV777(t *testing.T) {
	// LoginKeyPacket rejects >512 byte arrays.
	var lw java.Writer
	lw.ByteArray(make([]byte, 513))
	lw.ByteArray(make([]byte, 4))
	lr := java.NewReader(lw.B)
	var kp LoginKeyPacket
	kp.Decode(lr)
	if lr.Err() == nil {
		t.Fatal("LoginKeyPacket accepted >512 byte key")
	}

	// DecodeItemStackWith rejects negative count.
	var iw java.Writer
	iw.VarInt(-1)
	ir := java.NewReader(iw.B)
	_ = DecodeItemStackWith(ir, false, nil)
	if ir.Err() == nil {
		t.Fatal("DecodeItemStackWith accepted negative count")
	}

	// decodeComponent drops Raw when known component decodes cleanly into Value.
	var cw java.Writer
	cw.ByteArray([]byte{0x04})
	cr := java.NewReader(cw.B)
	dc := decodeComponent(cr, ComponentDamage, true, nil, 0)
	if cr.Err() != nil || dc.Value != int32(4) || dc.Raw != nil {
		t.Fatalf("decodeComponent got %+v err=%v, want Value=4 Raw=nil", dc, cr.Err())
	}

	// Paletted helpers guard bpe > 64 without divide-by-zero panic.
	if got := PackPalettedIndices([]int32{1}, 65); got != nil {
		t.Fatalf("PackPalettedIndices(bpe=65) = %v, want nil", got)
	}
	if got := UnpackPalettedIndices([]uint64{1}, 65, 1); got != nil {
		t.Fatalf("UnpackPalettedIndices(bpe=65) = %v, want nil", got)
	}

	// DecodeChunkSections rejects negative count.
	if _, err := DecodeChunkSections(nil, -1); err == nil {
		t.Fatal("DecodeChunkSections accepted negative count")
	}
}

func TestBundleContentsRoundTripAndLimits(t *testing.T) {
	// Empty bundle contents.
	empty := ItemStack{
		Count:  1,
		ItemID: 900,
		Patch: DataComponentPatch{
			Added: []DataComponent{{TypeID: ComponentBundleContents, Value: []ItemStack(nil)}},
		},
	}
	for _, delimited := range []bool{false, true} {
		var w java.Writer
		EncodeItemStackWith(&w, empty, delimited, nil)
		if w.Err() != nil {
			t.Fatalf("encode empty bundle (delimited=%v): %v", delimited, w.Err())
		}
		r := java.NewReader(w.B)
		got := DecodeItemStackWith(r, delimited, nil)
		if r.Err() != nil || r.Len() != 0 {
			t.Fatalf("decode empty bundle (delimited=%v): err=%v rem=%d", delimited, r.Err(), r.Len())
		}
		if len(got.Patch.Added) != 1 || got.Patch.Added[0].TypeID != ComponentBundleContents {
			t.Fatalf("unexpected empty bundle component: %+v", got)
		}
		if items, ok := got.Patch.Added[0].Value.([]ItemStack); !ok || len(items) != 0 {
			t.Fatalf("empty bundle items = %#v, want empty []ItemStack", got.Patch.Added[0].Value)
		}
	}

	// Nested bundle contents up to depth 4 (outer + 3 nested levels = 4 bundle_contents components).
	makeBundle := func(inner []ItemStack) ItemStack {
		return ItemStack{
			Count:  1,
			ItemID: 900,
			Patch: DataComponentPatch{
				Added: []DataComponent{{TypeID: ComponentBundleContents, Value: inner}},
			},
		}
	}
	leaf := ItemStack{
		Count:  16,
		ItemID: 42,
		Patch: DataComponentPatch{
			Added: []DataComponent{{TypeID: ComponentDamage, Value: int32(3)}},
		},
	}
	level4 := makeBundle([]ItemStack{leaf})
	level3 := makeBundle([]ItemStack{level4})
	level2 := makeBundle([]ItemStack{level3})
	level1 := makeBundle([]ItemStack{level2})
	for _, delimited := range []bool{false, true} {
		var w java.Writer
		EncodeItemStackWith(&w, level1, delimited, nil)
		if w.Err() != nil {
			t.Fatalf("encode depth-4 bundle (delimited=%v): %v", delimited, w.Err())
		}
		r := java.NewReader(w.B)
		got := DecodeItemStackWith(r, delimited, nil)
		if r.Err() != nil || r.Len() != 0 || !reflect.DeepEqual(got, level1) {
			t.Fatalf("round-trip depth-4 bundle (delimited=%v): err=%v rem=%d\n got: %#v\nwant: %#v", delimited, r.Err(), r.Len(), got, level1)
		}
	}

	// Depth 5 exceeds maxBundleDepth (4) and must fail on decode for both non-delimited and delimited.
	buildDeepRaw := func(levels int, delimited bool) []byte {
		var inner java.Writer
		inner.VarInt(0) // empty innermost bundle_contents
		for i := 1; i < levels; i++ {
			var cur java.Writer
			cur.VarInt(1)   // 1 item in bundle
			cur.VarInt(900) // ItemID
			cur.VarInt(1)   // Count
			cur.VarInt(1)   // added count
			cur.VarInt(0)   // removed count
			cur.VarInt(ComponentBundleContents)
			cur.Bytes(inner.B)
			inner = cur
		}
		var out java.Writer
		out.VarInt(1)   // outer stack count
		out.VarInt(900) // outer stack itemID
		out.VarInt(1)   // added count
		out.VarInt(0)   // removed count
		out.VarInt(ComponentBundleContents)
		if delimited {
			out.ByteArray(inner.B)
		} else {
			out.Bytes(inner.B)
		}
		return out.B
	}
	for _, delimited := range []bool{false, true} {
		r := java.NewReader(buildDeepRaw(maxBundleDepth+1, delimited))
		_ = DecodeItemStackWith(r, delimited, nil)
		if r.Err() == nil {
			t.Fatalf("expected depth-%d bundle (delimited=%v) to fail decode", maxBundleDepth+1, delimited)
		}
	}

	// Bundle with empty (count=0) item template must fail both encode and decode.
	bad := makeBundle([]ItemStack{{Count: 0, ItemID: 1}})
	var bw java.Writer
	EncodeItemStackWith(&bw, bad, false, nil)
	if bw.Err() == nil {
		t.Fatal("expected error encoding zero-count item inside bundle_contents")
	}
	var br java.Writer
	br.VarInt(1)   // outer count
	br.VarInt(900) // outer itemID
	br.VarInt(1)   // added
	br.VarInt(0)   // removed
	br.VarInt(ComponentBundleContents)
	br.VarInt(1) // 1 element
	br.VarInt(1) // element ItemID
	br.VarInt(0) // element Count (invalid)
	rdr := java.NewReader(br.B)
	_ = DecodeItemStackWith(rdr, false, nil)
	if rdr.Err() == nil {
		t.Fatal("expected error decoding zero-count item inside bundle_contents")
	}

	// Verify ItemStackTemplate wire order inside bundle_contents: ItemID first, Count second.
	one := makeBundle([]ItemStack{{ItemID: 777, Count: 5}})
	var tw java.Writer
	EncodeItemStackWith(&tw, one, false, nil)
	tr := java.NewReader(tw.B)
	_ = tr.VarInt() // outer count = 1
	_ = tr.VarInt() // outer itemID = 900
	_ = tr.VarInt() // added = 1
	_ = tr.VarInt() // removed = 0
	if cid := tr.VarInt(); cid != ComponentBundleContents {
		t.Fatalf("bundle component ID = %d, want %d", cid, ComponentBundleContents)
	}
	if n, iid, cnt := tr.VarInt(), tr.VarInt(), tr.VarInt(); n != 1 || iid != 777 || cnt != 5 {
		t.Fatalf("bundle item template = (len=%d, itemID=%d, count=%d), want (1, 777, 5)", n, iid, cnt)
	}
}

func TestBundleItemSelectedPacket(t *testing.T) {
	assertPacketRT(t, &PlayC2SBundleItemSelectedPacket{SlotIndex: 36, SelectedItemIndex: 2})
	assertPacketRT(t, &PlayC2SBundleItemSelectedPacket{SlotIndex: 40, SelectedItemIndex: -1})

	var w java.Writer
	(&PlayC2SBundleItemSelectedPacket{SlotIndex: 1, SelectedItemIndex: -2}).Encode(&w)
	r := java.NewReader(w.B)
	var got PlayC2SBundleItemSelectedPacket
	got.Decode(r)
	if r.Err() == nil {
		t.Fatal("expected error on SelectedItemIndex < -1")
	}
}

func TestUpdateRecipesPacketRoundTrip(t *testing.T) {
	pk := &PlayS2CUpdateRecipesPacket{
		PropertySets: []RecipePropertySet{
			{Key: "minecraft:furnace_input", Items: []int32{1, 2, 3}},
			{Key: "minecraft:smithing_base", Items: nil},
		},
		StonecutterRecipes: []StonecutterRecipeDisplay{
			{
				Input:  RecipeIngredient{Items: []int32{10, 11}},
				Result: SlotDisplay{TypeID: SlotDisplayItem, ItemID: 20},
			},
			{
				Input: RecipeIngredient{Tag: "minecraft:stone_bricks"},
				Result: SlotDisplay{
					TypeID: SlotDisplayItemStack,
					Stack: ItemStack{
						ItemID: 30,
						Count:  2,
						Patch: DataComponentPatch{
							Added: []DataComponent{
								{TypeID: ComponentDamage, Value: int32(4)},
								{TypeID: ComponentBundleContents, Value: []ItemStack{{ItemID: 55, Count: 1}}},
							},
						},
					},
				},
			},
			{
				Input:  RecipeIngredient{Items: []int32{99}},
				Result: SlotDisplay{TypeID: SlotDisplayEmpty},
			},
		},
	}
	assertPacketRT(t, pk)

	// Unsupported slot display type fails cleanly.
	var bad java.Writer
	bad.VarInt(0) // 0 property sets
	bad.VarInt(1) // 1 stonecutter recipe
	bad.VarInt(1) // empty holder set (0 items)
	bad.VarInt(99)
	r := java.NewReader(bad.B)
	var got PlayS2CUpdateRecipesPacket
	got.Decode(r)
	if r.Err() == nil {
		t.Fatal("expected error on unsupported SlotDisplay type")
	}

	// Encoding more than maxRecipeItems fails cleanly to match decodeRecipeIngredient.
	var tooMany java.Writer
	(RecipeIngredient{Items: make([]int32, maxRecipeItems+1)}).encode(&tooMany)
	if tooMany.Err() == nil {
		t.Fatalf("expected error encoding %d recipe ingredient items", maxRecipeItems+1)
	}
}

func TestRecipeBookAddSlotDisplayTagHolderSet(t *testing.T) {
	pk := &PlayS2CRecipeBookAddPacket{
		Entries: []RecipeBookEntry{
			{
				Contents: RecipeDisplayEntry{
					ID: 1,
					Display: RecipeDisplay{
						TypeID: RecipeDisplayCraftingShapeless,
						Ingredients: []SlotDisplay{
							{TypeID: SlotDisplayTag, Tag: "minecraft:planks"},
							{TypeID: SlotDisplayComposite, Contents: []SlotDisplay{
								{TypeID: SlotDisplayItem, ItemID: 12},
								{TypeID: SlotDisplayTag, Tag: "minecraft:logs"},
							}},
						},
						Result:          SlotDisplay{TypeID: SlotDisplayItem, ItemID: 20},
						CraftingStation: SlotDisplay{TypeID: SlotDisplayItem, ItemID: 30},
					},
					Category:             RecipeBookCatCraftingBuildingBlocks,
					CraftingRequirements: java.Some([]RecipeIngredient{{Items: []int32{1, 2}}}),
				},
			},
		},
		Replace: true,
	}
	assertPacketRT(t, pk)

	// Verify SlotDisplayTag encodes ByteBufCodecs.holderSet named-tag prefix (0) before Identifier.
	var w java.Writer
	(SlotDisplay{TypeID: SlotDisplayTag, Tag: "minecraft:planks"}).encodeWith(&w, nil)
	if w.Err() != nil {
		t.Fatalf("encode SlotDisplayTag: %v", w.Err())
	}
	if len(w.B) < 3 || w.B[0] != byte(SlotDisplayTag) || w.B[1] != 0 {
		t.Fatalf("SlotDisplayTag wire prefix = %x, want [%02x 00 ...]", w.B, SlotDisplayTag)
	}

	// Non-zero holderSet prefix must fail cleanly on decode.
	var bad java.Writer
	bad.VarInt(SlotDisplayTag)
	bad.VarInt(2)
	bad.VarInt(10)
	r := java.NewReader(bad.B)
	_ = decodeSlotDisplayWith(r, nil)
	if r.Err() == nil {
		t.Fatal("expected error decoding SlotDisplayTag with non-zero holder set prefix")
	}
}

func TestEntityPositionSyncV777OmitsYHeadRot(t *testing.T) {
	pk := &PlayS2CEntityPositionSyncPacket{
		EntityID: 77,
		Position: PositionPath{Type: 0, EndPosition: Vec3{1, 2, 3}},
		YRot:     90,
		XRot:     -15,
		YHeadRot: 123.5,
		OnGround: true,
	}
	var w java.Writer
	pk.Encode(&w)
	r := java.NewReader(w.B)
	var got PlayS2CEntityPositionSyncPacket
	got.Decode(r)
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("v777 EntityPositionSync decode err=%v rem=%d", r.Err(), r.Len())
	}
	if got.YHeadRot != 0 {
		t.Fatalf("v777 EntityPositionSync should not encode YHeadRot, got %v", got.YHeadRot)
	}
	if got.EntityID != 77 || got.YRot != 90 || got.XRot != -15 || !got.OnGround {
		t.Fatalf("v777 EntityPositionSync mismatch: %+v", got)
	}
}

func TestChargedProjectilesRoundTripAndLimits(t *testing.T) {
	if ComponentChargedProjectiles != 51 {
		t.Fatalf("ComponentChargedProjectiles = %d, want 51", ComponentChargedProjectiles)
	}

	makeCrossbow := func(projectiles []ItemStack) ItemStack {
		return ItemStack{
			Count:  1,
			ItemID: 1120,
			Patch: DataComponentPatch{
				Added: []DataComponent{{TypeID: ComponentChargedProjectiles, Value: projectiles}},
			},
		}
	}

	// Empty charged_projectiles (unloaded crossbow).
	empty := makeCrossbow(nil)
	for _, delimited := range []bool{false, true} {
		var w java.Writer
		EncodeItemStackWith(&w, empty, delimited, nil)
		if w.Err() != nil {
			t.Fatalf("encode empty charged_projectiles (delimited=%v): %v", delimited, w.Err())
		}
		r := java.NewReader(w.B)
		got := DecodeItemStackWith(r, delimited, nil)
		if r.Err() != nil || r.Len() != 0 {
			t.Fatalf("decode empty charged_projectiles (delimited=%v): err=%v rem=%d", delimited, r.Err(), r.Len())
		}
		if len(got.Patch.Added) != 1 || got.Patch.Added[0].TypeID != ComponentChargedProjectiles {
			t.Fatalf("unexpected empty charged_projectiles component: %+v", got)
		}
		if items, ok := got.Patch.Added[0].Value.([]ItemStack); !ok || len(items) != 0 {
			t.Fatalf("empty charged_projectiles items = %#v, want empty []ItemStack", got.Patch.Added[0].Value)
		}
	}

	// Multishot crossbow carrying 3 projectiles including a tipped arrow with PotionContents.
	loaded := makeCrossbow([]ItemStack{
		{ItemID: 777, Count: 1},
		{
			ItemID: 1121,
			Count:  1,
			Patch: DataComponentPatch{
				Added: []DataComponent{{
					TypeID: ComponentPotionContents,
					Value:  PotionContents{Potion: java.Some[int32](9)},
				}},
			},
		},
		{ItemID: 777, Count: 1},
	})
	for _, delimited := range []bool{false, true} {
		var w java.Writer
		EncodeItemStackWith(&w, loaded, delimited, nil)
		if w.Err() != nil {
			t.Fatalf("encode loaded crossbow (delimited=%v): %v", delimited, w.Err())
		}
		r := java.NewReader(w.B)
		got := DecodeItemStackWith(r, delimited, nil)
		if r.Err() != nil || r.Len() != 0 || !reflect.DeepEqual(got, loaded) {
			t.Fatalf("round-trip loaded crossbow (delimited=%v): err=%v rem=%d\n got: %#v\nwant: %#v", delimited, r.Err(), r.Len(), got, loaded)
		}
	}

	// Verify ItemStackTemplate wire order: len, ItemID, Count, patch.
	one := makeCrossbow([]ItemStack{{ItemID: 777, Count: 1}})
	var tw java.Writer
	EncodeItemStackWith(&tw, one, false, nil)
	tr := java.NewReader(tw.B)
	_ = tr.VarInt() // outer count = 1
	_ = tr.VarInt() // outer itemID = 1120
	_ = tr.VarInt() // added = 1
	_ = tr.VarInt() // removed = 0
	if cid := tr.VarInt(); cid != ComponentChargedProjectiles {
		t.Fatalf("charged_projectiles component ID = %d, want %d", cid, ComponentChargedProjectiles)
	}
	if n, iid, cnt := tr.VarInt(), tr.VarInt(), tr.VarInt(); n != 1 || iid != 777 || cnt != 1 {
		t.Fatalf("charged_projectiles template = (len=%d, itemID=%d, count=%d), want (1, 777, 1)", n, iid, cnt)
	}

	// Zero-count projectile must fail both encode and decode.
	bad := makeCrossbow([]ItemStack{{Count: 0, ItemID: 777}})
	var bw java.Writer
	EncodeItemStackWith(&bw, bad, false, nil)
	if bw.Err() == nil {
		t.Fatal("expected error encoding zero-count item inside charged_projectiles")
	}
	var br java.Writer
	br.VarInt(1)
	br.VarInt(1120)
	br.VarInt(1)
	br.VarInt(0)
	br.VarInt(ComponentChargedProjectiles)
	br.VarInt(1)
	br.VarInt(777)
	br.VarInt(0)
	rdr := java.NewReader(br.B)
	_ = DecodeItemStackWith(rdr, false, nil)
	if rdr.Err() == nil {
		t.Fatal("expected error decoding zero-count item inside charged_projectiles")
	}

	// Depth exceeding maxBundleDepth (4) must fail decode for both non-delimited and delimited.
	var inner java.Writer
	inner.VarInt(0)
	for i := 1; i < maxBundleDepth+1; i++ {
		var cur java.Writer
		cur.VarInt(1)
		cur.VarInt(1120)
		cur.VarInt(1)
		cur.VarInt(1)
		cur.VarInt(0)
		cur.VarInt(ComponentChargedProjectiles)
		cur.Bytes(inner.B)
		inner = cur
	}
	for _, delimited := range []bool{false, true} {
		var out java.Writer
		out.VarInt(1)
		out.VarInt(1120)
		out.VarInt(1)
		out.VarInt(0)
		out.VarInt(ComponentChargedProjectiles)
		if delimited {
			out.ByteArray(inner.B)
		} else {
			out.Bytes(inner.B)
		}
		r := java.NewReader(out.B)
		_ = DecodeItemStackWith(r, delimited, nil)
		if r.Err() == nil {
			t.Fatalf("expected depth-%d charged_projectiles (delimited=%v) to fail decode", maxBundleDepth+1, delimited)
		}
	}

	// Oversized projectile list (> maxBundleItems) must fail decode.
	var ow java.Writer
	ow.VarInt(1)
	ow.VarInt(1120)
	ow.VarInt(1)
	ow.VarInt(0)
	ow.VarInt(ComponentChargedProjectiles)
	ow.VarInt(maxBundleItems + 1)
	or := java.NewReader(ow.B)
	_ = DecodeItemStackWith(or, false, nil)
	if or.Err() == nil {
		t.Fatalf("expected list len %d in charged_projectiles to fail decode", maxBundleItems+1)
	}
}

func TestChunkSectionsPerBlockBiomes264(t *testing.T) {
	// 2-biome linear palette (bpe=1, 4096 entries -> 64 uint64 words).
	linIdx := make([]int32, chunkSectionEntries)
	for i := range linIdx {
		linIdx[i] = int32(i & 1)
	}
	// 40-biome hashmap palette (bpe=6, 4096 entries -> 410 uint64 words, maxIndirectBits=8).
	hashPal := make([]int32, 40)
	for i := range hashPal {
		hashPal[i] = int32(i + 5)
	}
	hashIdx := make([]int32, chunkSectionEntries)
	for i := range hashIdx {
		hashIdx[i] = int32(i % len(hashPal))
	}
	secs := []LevelChunkSection{
		{
			BlockCount: 0,
			States:     NewSinglePalettedContainer(0),
			Biomes:     NewSinglePalettedContainer(12),
		},
		{
			BlockCount: 16,
			States:     NewSinglePalettedContainer(1),
			Biomes: PalettedContainer{
				BitsPerEntry: 1,
				Palette:      []int32{3, 7},
				Data:         PackPalettedIndices(linIdx, 1),
			},
		},
		{
			BlockCount: 32,
			States:     NewSinglePalettedContainer(2),
			Biomes: PalettedContainer{
				BitsPerEntry: 6,
				Palette:      hashPal,
				Data:         PackPalettedIndices(hashIdx, 6),
			},
		},
	}

	raw, err := EncodeChunkSectionsWith(secs, true)
	if err != nil {
		t.Fatalf("EncodeChunkSectionsWith(perBlockBiomes=true): %v", err)
	}
	// 26.3 64-entry decoder must fail on multi-biome 4096-entry sections.
	if _, err := DecodeChunkSectionsWith(raw, len(secs), false); err == nil {
		t.Fatal("expected 64-entry biome decoder to reject 4096-entry 26.4 biome payload")
	}
	got, err := DecodeChunkSectionsWith(raw, len(secs), true)
	if err != nil {
		t.Fatalf("DecodeChunkSectionsWith(perBlockBiomes=true): %v", err)
	}
	if !reflect.DeepEqual(got, secs) {
		t.Fatalf("26.4 per-block biome round-trip mismatch:\n got=%#v\nwant=%#v", got, secs)
	}
}
