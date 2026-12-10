package javadata

import (
	"slices"
	"testing"
)

func TestMetadataConstants(t *testing.T) {
	if MinecraftVersion != "26.3" {
		t.Fatalf("MinecraftVersion = %q, want 26.3", MinecraftVersion)
	}
	if ProtocolVersion != 777 || WorldVersion != 5023 {
		t.Fatalf("version mismatch: protocol=%d world=%d", ProtocolVersion, WorldVersion)
	}
	if DataPackFormat != 121 || ResourcePackFormat != 97 {
		t.Fatalf("pack format mismatch: data=%d resource=%d", DataPackFormat, ResourcePackFormat)
	}
	checks := []struct {
		name string
		got  int
		want int
	}{
		{"BlockStateCount", BlockStateCount, 35723},
		{"BlockCount", BlockCount, 1286},
		{"ItemCount", ItemCount, 1658},
		{"EntityTypeCount", EntityTypeCount, 161},
		{"BiomeCount", BiomeCount, 67},
		{"SoundEventCount", SoundEventCount, 1991},
		{"ParticleTypeCount", ParticleTypeCount, 128},
		{"MobEffectCount", MobEffectCount, 40},
		{"MenuTypeCount", MenuTypeCount, 25},
		{"EnchantmentCount", EnchantmentCount, 43},
		{"DataComponentTypeCount", DataComponentTypeCount, 122},
		{"BlockEntityTypeCount", BlockEntityTypeCount, 49},
		{"SynchronizedRegistryCount", SynchronizedRegistryCount, 32},
		{"TagRegistryCount", TagRegistryCount, 15},
		{"EntityDataSerializerCount", EntityDataSerializerCount, 44},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestBlockStateAndBlockLookups(t *testing.T) {
	id, ok := DefaultBlockStateID("minecraft:air")
	if !ok || id != 0 {
		t.Fatalf("air default state = (%d, %v), want (0, true)", id, ok)
	}
	stoneID, ok := BlockStateID("stone", nil)
	if !ok || stoneID != 1 {
		t.Fatalf("stone default state = (%d, %v), want (1, true)", stoneID, ok)
	}
	if bid, ok := BlockID("minecraft:air"); !ok || bid != 0 {
		t.Fatalf("BlockID(air) = (%d, %v), want (0, true)", bid, ok)
	}
	if bname, ok := BlockName(0); !ok || bname != "minecraft:air" {
		t.Fatalf("BlockName(0) = (%q, %v), want (minecraft:air, true)", bname, ok)
	}
	if _, ok := BlockName(-1); ok {
		t.Fatalf("BlockName(-1) should be false")
	}
	if _, ok := BlockName(BlockCount); ok {
		t.Fatalf("BlockName(BlockCount) should be false")
	}
	assertBlockPropertyCases(t)
}

func assertBlockPropertyCases(t *testing.T) {
	t.Helper()
	stairsDefault, ok := DefaultBlockStateID("minecraft:oak_stairs")
	if !ok {
		t.Fatal("oak_stairs default state missing")
	}
	stairsEast, ok := BlockStateID("minecraft:oak_stairs", map[string]string{
		"facing": "east",
		"half":   "top",
	})
	if !ok || stairsEast == stairsDefault {
		t.Fatalf("oak_stairs override = (%d, %v), default=%d", stairsEast, ok, stairsDefault)
	}
	name, props, ok := BlockStateByID(stairsEast)
	if !ok || name != "minecraft:oak_stairs" || props["facing"] != "east" || props["half"] != "top" || props["waterlogged"] != "false" {
		t.Fatalf("BlockStateByID(%d) = (%q, %v, %v)", stairsEast, name, props, ok)
	}
	if _, ok := BlockStateID("minecraft:oak_stairs", map[string]string{"facing": "up"}); ok {
		t.Fatal("invalid enum property value should fail")
	}
	if _, ok := BlockStateID("minecraft:oak_stairs", map[string]string{"bogus": "x"}); ok {
		t.Fatal("unknown property name should fail")
	}
	if _, ok := BlockStateID("minecraft:not_a_block", nil); ok {
		t.Fatal("unknown block should fail")
	}
}

func TestBlockStateRoundTripAllStates(t *testing.T) {
	for id := int32(0); id < BlockStateCount; id++ {
		name, props, ok := BlockStateByID(id)
		if !ok || name == "" {
			t.Fatalf("BlockStateByID(%d) failed: (%q, %v)", id, name, ok)
		}
		got, ok := BlockStateID(name, props)
		if !ok || got != id {
			t.Fatalf("round-trip id=%d (%s %v) -> (%d, %v)", id, name, props, got, ok)
		}
	}
	if _, _, ok := BlockStateByID(-1); ok {
		t.Fatal("BlockStateByID(-1) should be false")
	}
	if _, _, ok := BlockStateByID(BlockStateCount); ok {
		t.Fatal("BlockStateByID(BlockStateCount) should be false")
	}
}

func TestBuiltinAndSyncRegistryLookups(t *testing.T) {
	checkRegistryRoundTrip(t, "item", ItemCount, ItemID, ItemName)
	checkRegistryRoundTrip(t, "entity_type", EntityTypeCount, EntityTypeID, EntityTypeName)
	checkRegistryRoundTrip(t, "worldgen/biome", BiomeCount, BiomeID, BiomeName)
	checkRegistryRoundTrip(t, "sound_event", SoundEventCount, SoundEventID, SoundEventName)
	checkRegistryRoundTrip(t, "particle_type", ParticleTypeCount, ParticleTypeID, ParticleTypeName)
	checkRegistryRoundTrip(t, "mob_effect", MobEffectCount, MobEffectID, MobEffectName)
	checkRegistryRoundTrip(t, "menu", MenuTypeCount, MenuTypeID, MenuTypeName)
	checkRegistryRoundTrip(t, "enchantment", EnchantmentCount, EnchantmentID, EnchantmentName)
	checkRegistryRoundTrip(t, "data_component_type", DataComponentTypeCount, DataComponentTypeID, DataComponentTypeName)
	checkRegistryRoundTrip(t, "block_entity_type", BlockEntityTypeCount, BlockEntityTypeID, BlockEntityTypeName)

	assertDataComponentIDs(t)
	assertKnownNames(t)
}

func checkRegistryRoundTrip(
	t *testing.T,
	reg string,
	wantCount int,
	idFn func(string) (int32, bool),
	nameFn func(int32) (string, bool),
) {
	t.Helper()
	for id := range int32(wantCount) {
		name, ok := nameFn(id)
		if !ok || name == "" {
			t.Fatalf("%s[%d] missing: (%q, %v)", reg, id, name, ok)
		}
		gotID, ok := idFn(name)
		if !ok || gotID != id {
			t.Fatalf("%s(%q) = (%d, %v), want %d", reg, name, gotID, ok, id)
		}
		genID, ok := RegistryID(reg, name)
		if !ok || genID != id {
			t.Fatalf("RegistryID(%q, %q) = (%d, %v), want %d", reg, name, genID, ok, id)
		}
		genName, ok := RegistryName("minecraft:"+reg, id)
		if !ok || genName != name {
			t.Fatalf("RegistryName(%q, %d) = (%q, %v), want %q", reg, id, genName, ok, name)
		}
	}
	if _, ok := nameFn(-1); ok {
		t.Fatalf("%s(-1) should be false", reg)
	}
	if _, ok := nameFn(int32(wantCount)); ok {
		t.Fatalf("%s(%d) should be false", reg, wantCount)
	}
}

func assertDataComponentIDs(t *testing.T) {
	t.Helper()
	want := map[string]int32{
		"minecraft:custom_data":         0,
		"minecraft:max_damage":          2,
		"minecraft:damage":              3,
		"minecraft:unbreakable":         4,
		"minecraft:custom_name":         6,
		"minecraft:lore":                11,
		"minecraft:enchantments":        13,
		"minecraft:stored_enchantments": 45,
		"minecraft:dyed_color":          47,
		"minecraft:map_id":              48,
		"minecraft:potion_contents":     53,
	}
	for k, w := range want {
		got, ok := DataComponentTypeID(k)
		if !ok || got != w {
			t.Errorf("DataComponentTypeID(%q) = (%d, %v), want %d", k, got, ok, w)
		}
	}
}

func assertKnownNames(t *testing.T) {
	t.Helper()
	if id, ok := ItemID("diamond_sword"); !ok || id <= 0 {
		t.Fatalf("ItemID(diamond_sword) = (%d, %v)", id, ok)
	}
	if id, ok := EntityTypeID("player"); !ok || id <= 0 {
		t.Fatalf("EntityTypeID(player) = (%d, %v)", id, ok)
	}
	if id, ok := BiomeID("plains"); !ok || id < 0 {
		t.Fatalf("BiomeID(plains) = (%d, %v)", id, ok)
	}
	if id, ok := RegistryID("dimension_type", "overworld"); !ok || id < 0 {
		t.Fatalf("RegistryID(dimension_type, overworld) = (%d, %v)", id, ok)
	}
	if _, ok := RegistryID("no_such_registry", "x"); ok {
		t.Fatal("missing registry should return false")
	}
}

func TestSynchronizedRegistriesAndFallbackNBT(t *testing.T) {
	names := SynchronizedRegistryNames()
	if len(names) != SynchronizedRegistryCount {
		t.Fatalf("len(SynchronizedRegistryNames) = %d, want %d", len(names), SynchronizedRegistryCount)
	}
	if !slices.Contains(names, "minecraft:worldgen/biome") ||
		!slices.Contains(names, "minecraft:dimension_type") ||
		!slices.Contains(names, "minecraft:block_transformer") {
		t.Fatalf("unexpected synchronized registries: %v", names)
	}

	core := CoreKnownPack()
	if core != (KnownPack{Namespace: "minecraft", ID: "core", Version: "26.3"}) {
		t.Fatalf("CoreKnownPack() = %+v", core)
	}
	if !HasCoreKnownPack([]KnownPack{core}) {
		t.Fatal("HasCoreKnownPack should be true")
	}
	if HasCoreKnownPack([]KnownPack{{Namespace: "minecraft", ID: "core", Version: "26.2"}}) {
		t.Fatal("HasCoreKnownPack should reject 26.2")
	}

	withCore := SynchronizedRegistries([]KnownPack{core})
	for _, r := range withCore {
		for _, e := range r.Entries {
			if e.Data != nil {
				t.Fatalf("expected nil data with core pack for %s/%s, got %d bytes", r.Name, e.Name, len(e.Data))
			}
		}
	}

	assertFallbackNBT(t, nil)
	assertFallbackNBT(t, []KnownPack{{Namespace: "minecraft", ID: "core", Version: "26.2"}})
	assertSyncMutationIsolation(t)
}

func assertFallbackNBT(t *testing.T, packs []KnownPack) {
	t.Helper()
	regs := SynchronizedRegistries(packs)
	if len(regs) != SynchronizedRegistryCount {
		t.Fatalf("len(regs) = %d, want %d", len(regs), SynchronizedRegistryCount)
	}
	totalBytes := 0
	for _, r := range regs {
		if len(r.Entries) == 0 {
			t.Fatalf("empty synchronized registry %s", r.Name)
		}
		for _, e := range r.Entries {
			if len(e.Data) == 0 {
				t.Fatalf("missing fallback NBT for %s/%s", r.Name, e.Name)
			}
			tag := e.Data[0]
			if tag != 0x0a && !(r.Name == "minecraft:block_transformer" && tag == 0x09) {
				t.Fatalf("unexpected root NBT tag 0x%02x for %s/%s", tag, r.Name, e.Name)
			}
			totalBytes += len(e.Data)
		}
	}
	if totalBytes != 147864 {
		t.Fatalf("total fallback NBT bytes = %d, want 147864", totalBytes)
	}
}

func assertSyncMutationIsolation(t *testing.T) {
	t.Helper()
	entries, ok := SynchronizedRegistryEntries("worldgen/biome", nil)
	if !ok || len(entries) != BiomeCount {
		t.Fatalf("SynchronizedRegistryEntries(worldgen/biome) = (%d, %v)", len(entries), ok)
	}
	origFirst := entries[0].Data[0]
	entries[0].Data[0] ^= 0xff

	entries2, ok := SynchronizedRegistryEntries("minecraft:worldgen/biome", nil)
	if !ok || entries2[0].Data[0] != origFirst {
		t.Fatalf("mutating returned slice corrupted cached fallback NBT")
	}
	if _, ok := SynchronizedRegistryEntries("minecraft:unknown_sync_reg", nil); ok {
		t.Fatal("unknown sync registry should return false")
	}
}

func TestVanillaTags(t *testing.T) {
	all := VanillaTags()
	if len(all) != TagRegistryCount {
		t.Fatalf("len(VanillaTags) = %d, want %d", len(all), TagRegistryCount)
	}
	for _, tr := range all {
		if len(tr.Tags) == 0 {
			t.Fatalf("tag registry %s is empty", tr.Registry)
		}
		for _, tag := range tr.Tags {
			if len(tag.IDs) == 0 && tag.Name == "" {
				t.Fatalf("empty tag name in %s", tr.Registry)
			}
			for _, id := range tag.IDs {
				if id < 0 {
					t.Fatalf("tag %s #%s has negative id %d", tr.Registry, tag.Name, id)
				}
				if tr.Registry == "minecraft:point_of_interest_type" {
					continue
				}
				if _, ok := RegistryName(tr.Registry, id); !ok {
					t.Fatalf("tag %s #%s references unknown id %d", tr.Registry, tag.Name, id)
				}
			}
		}
	}

	assertTagLookupHelpers(t)
}

func assertTagLookupHelpers(t *testing.T) {
	t.Helper()
	blockTags, ok := VanillaTagsForRegistry("block")
	if !ok || len(blockTags) == 0 {
		t.Fatalf("VanillaTagsForRegistry(block) = (%d, %v)", len(blockTags), ok)
	}
	logs1, ok := VanillaTagIDs("block", "logs")
	if !ok || len(logs1) == 0 {
		t.Fatalf("VanillaTagIDs(block, logs) failed")
	}
	logs2, ok := VanillaTagIDs("minecraft:block", "#minecraft:logs")
	if !ok || !slices.Equal(logs1, logs2) {
		t.Fatalf("normalized tag lookup mismatch")
	}
	logs1[0] = -999
	logs3, _ := VanillaTagIDs("block", "logs")
	if logs3[0] == -999 {
		t.Fatal("mutating returned tag IDs corrupted cache")
	}

	stoneBID, ok := BlockID("minecraft:stone")
	if !ok || !TagContainsID("block", "mineable/pickaxe", stoneBID) {
		t.Fatalf("expected stone (%d) in block #mineable/pickaxe", stoneBID)
	}
	airBID, _ := BlockID("minecraft:air")
	if TagContainsID("block", "logs", airBID) {
		t.Fatalf("air should not be in block #logs")
	}
	waterFID, ok := RegistryID("fluid", "water")
	if !ok || !TagContainsID("fluid", "#water", waterFID) {
		t.Fatalf("expected water fluid (%d) in fluid #water", waterFID)
	}
}
