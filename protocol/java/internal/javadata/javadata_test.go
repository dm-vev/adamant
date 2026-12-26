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
			if tag != 0x0a && (r.Name != "minecraft:block_transformer" || tag != 0x09) {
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

func TestProtocolsAndTableMetadata(t *testing.T) {
	protos := Protocols()
	want := []int32{775, 776, 777, 778, 779}
	if !slices.Equal(protos, want) {
		t.Fatalf("Protocols() = %v, want %v", protos, want)
	}
	protos[0] = 999
	if !slices.Equal(Protocols(), want) {
		t.Fatalf("mutating Protocols() affected internal slice")
	}
	if tbl, ok := ForProtocol(774); ok || tbl != nil {
		t.Fatalf("ForProtocol(774) = (%v, %v), want (nil, false)", tbl, ok)
	}

	latest := Latest()
	t777, ok := ForProtocol(777)
	if !ok || latest != t777 {
		t.Fatalf("Latest() mismatch against ForProtocol(777)")
	}
	if latest.Version() != MinecraftVersion || latest.Protocol() != ProtocolVersion || latest.WorldVersion() != WorldVersion {
		t.Fatalf("Latest metadata mismatch: %s %d %d", latest.Version(), latest.Protocol(), latest.WorldVersion())
	}
	if latest.DataPackFormat() != DataPackFormat || latest.ResourcePackFormat() != ResourcePackFormat ||
		latest.BlockStateCount() != BlockStateCount || latest.BlockCount() != BlockCount ||
		latest.ItemCount() != ItemCount || latest.EntityTypeCount() != EntityTypeCount ||
		latest.BiomeCount() != BiomeCount || latest.SoundEventCount() != SoundEventCount ||
		latest.ParticleTypeCount() != ParticleTypeCount || latest.MobEffectCount() != MobEffectCount ||
		latest.MenuTypeCount() != MenuTypeCount || latest.EnchantmentCount() != EnchantmentCount ||
		latest.DataComponentTypeCount() != DataComponentTypeCount || latest.BlockEntityTypeCount() != BlockEntityTypeCount ||
		latest.SynchronizedRegistryCount() != SynchronizedRegistryCount || latest.TagRegistryCount() != TagRegistryCount ||
		latest.EntityDataSerializerCount() != EntityDataSerializerCount {
		t.Fatalf("Latest table counts diverged from meta_generated constants")
	}

	t775, ok := ForProtocol(775)
	if !ok {
		t.Fatal("ForProtocol(775) missing")
	}
	if t775.Version() != "26.1.2" || t775.Protocol() != 775 || t775.WorldVersion() != 4790 ||
		t775.DataPackFormat() != 101 || t775.ResourcePackFormat() != 84 ||
		t775.BlockStateCount() != 29873 || t775.BlockCount() != 1168 || t775.ItemCount() != 1506 ||
		t775.EntityTypeCount() != 157 || t775.BiomeCount() != 65 || t775.SoundEventCount() != 1902 ||
		t775.ParticleTypeCount() != 117 || t775.MobEffectCount() != 40 || t775.MenuTypeCount() != 25 ||
		t775.EnchantmentCount() != 43 || t775.DataComponentTypeCount() != 110 ||
		t775.BlockEntityTypeCount() != 49 || t775.SynchronizedRegistryCount() != 28 ||
		t775.TagRegistryCount() != 15 || t775.EntityDataSerializerCount() != 43 {
		t.Fatalf("v775 metadata mismatch: %+v", t775.meta)
	}

	t776, ok := ForProtocol(776)
	if !ok {
		t.Fatal("ForProtocol(776) missing")
	}
	if t776.Version() != "26.2" || t776.Protocol() != 776 || t776.WorldVersion() != 4903 ||
		t776.DataPackFormat() != 107 || t776.ResourcePackFormat() != 88 ||
		t776.BlockStateCount() != 32366 || t776.BlockCount() != 1196 || t776.ItemCount() != 1537 ||
		t776.EntityTypeCount() != 158 || t776.BiomeCount() != 66 || t776.SoundEventCount() != 1968 ||
		t776.ParticleTypeCount() != 125 || t776.MobEffectCount() != 40 || t776.MenuTypeCount() != 25 ||
		t776.EnchantmentCount() != 43 || t776.DataComponentTypeCount() != 111 ||
		t776.BlockEntityTypeCount() != 49 || t776.SynchronizedRegistryCount() != 29 ||
		t776.TagRegistryCount() != 15 || t776.EntityDataSerializerCount() != 43 {
		t.Fatalf("v776 metadata mismatch: %+v", t776.meta)
	}
}

func TestMultiProtocolKnownPacksAndTables(t *testing.T) {
	t775, _ := ForProtocol(775)
	if core := t775.CoreKnownPack(); core != (KnownPack{Namespace: "minecraft", ID: "core", Version: "26.1.2"}) {
		t.Fatalf("v775 CoreKnownPack() = %+v", core)
	}
	if !t775.HasCoreKnownPack([]KnownPack{{Namespace: "minecraft", ID: "core", Version: "26.1.2"}}) {
		t.Fatal("v775 should accept exact 26.1.2 known pack")
	}
	for _, older := range []string{"26.1", "26.1.1", "26.2", "26.3"} {
		packs := []KnownPack{{Namespace: "minecraft", ID: "core", Version: older}}
		if t775.HasCoreKnownPack(packs) {
			t.Fatalf("v775 HasCoreKnownPack should reject %q", older)
		}
		regs := t775.SynchronizedRegistries(packs)
		if len(regs) != t775.SynchronizedRegistryCount() {
			t.Fatalf("v775 sync registry count mismatch for %s", older)
		}
		for _, r := range regs {
			for _, e := range r.Entries {
				if len(e.Data) == 0 {
					t.Fatalf("v775 expected fallback NBT for client known pack %q on %s/%s", older, r.Name, e.Name)
				}
			}
		}
	}

	t776, _ := ForProtocol(776)
	if core := t776.CoreKnownPack(); core != (KnownPack{Namespace: "minecraft", ID: "core", Version: "26.2"}) {
		t.Fatalf("v776 CoreKnownPack() = %+v", core)
	}
	if t776.HasCoreKnownPack([]KnownPack{{Namespace: "minecraft", ID: "core", Version: "26.1.2"}}) {
		t.Fatal("v776 should reject 26.1.2 known pack")
	}

	for _, proto := range []int32{775, 776, 778, 779} {
		tbl, _ := ForProtocol(proto)
		checkTableRoundTrip(t, tbl)
	}
}

func checkTableRoundTrip(t *testing.T, tbl *Table) {
	t.Helper()
	for id := range int32(tbl.BlockStateCount()) {
		name, props, ok := tbl.BlockStateByID(id)
		if !ok || name == "" {
			t.Fatalf("v%d BlockStateByID(%d) failed", tbl.Protocol(), id)
		}
		got, ok := tbl.BlockStateID(name, props)
		if !ok || got != id {
			t.Fatalf("v%d round-trip state %d (%s %v) -> (%d, %v)", tbl.Protocol(), id, name, props, got, ok)
		}
	}
	checkRegistry := func(reg string, count int, idFn func(string) (int32, bool), nameFn func(int32) (string, bool)) {
		for id := range int32(count) {
			name, ok := nameFn(id)
			if !ok || name == "" {
				t.Fatalf("v%d %s[%d] missing", tbl.Protocol(), reg, id)
			}
			got, ok := idFn(name)
			if !ok || got != id {
				t.Fatalf("v%d %s(%q) = (%d, %v), want %d", tbl.Protocol(), reg, name, got, ok, id)
			}
		}
	}
	checkRegistry("item", tbl.ItemCount(), tbl.ItemID, tbl.ItemName)
	checkRegistry("entity_type", tbl.EntityTypeCount(), tbl.EntityTypeID, tbl.EntityTypeName)
	checkRegistry("worldgen/biome", tbl.BiomeCount(), tbl.BiomeID, tbl.BiomeName)
	checkRegistry("sound_event", tbl.SoundEventCount(), tbl.SoundEventID, tbl.SoundEventName)
	checkRegistry("particle_type", tbl.ParticleTypeCount(), tbl.ParticleTypeID, tbl.ParticleTypeName)
	checkRegistry("mob_effect", tbl.MobEffectCount(), tbl.MobEffectID, tbl.MobEffectName)
	checkRegistry("menu", tbl.MenuTypeCount(), tbl.MenuTypeID, tbl.MenuTypeName)
	checkRegistry("enchantment", tbl.EnchantmentCount(), tbl.EnchantmentID, tbl.EnchantmentName)
	checkRegistry("data_component_type", tbl.DataComponentTypeCount(), tbl.DataComponentTypeID, tbl.DataComponentTypeName)
	checkRegistry("block_entity_type", tbl.BlockEntityTypeCount(), tbl.BlockEntityTypeID, tbl.BlockEntityTypeName)
	if tags := tbl.VanillaTags(); len(tags) != tbl.TagRegistryCount() {
		t.Fatalf("v%d VanillaTags count = %d, want %d", tbl.Protocol(), len(tags), tbl.TagRegistryCount())
	}
}

func TestExhaustiveLosslessFallbacksFrom777(t *testing.T) {
	src := Latest()
	for _, proto := range []int32{775, 776, 778, 779} {
		dst, ok := ForProtocol(proto)
		if !ok {
			t.Fatalf("missing table v%d", proto)
		}
		checkAll777BlockStatesResolve(t, src, dst)
		checkAll777RegistriesResolve(t, src, dst)
	}
}

func checkAll777BlockStatesResolve(t *testing.T, src, dst *Table) {
	t.Helper()
	for id := range int32(src.BlockStateCount()) {
		name, props, ok := src.BlockStateByID(id)
		if !ok {
			t.Fatalf("v777 BlockStateByID(%d) failed", id)
		}
		resolvedID, fbName, _, ok := dst.ResolveBlockState(name, props)
		if !ok || fbName == "" || resolvedID < 0 || int(resolvedID) >= dst.BlockStateCount() {
			t.Fatalf("v%d ResolveBlockState(%q, %v) = (%d, %q, %v)", dst.Protocol(), name, props, resolvedID, fbName, ok)
		}
		gotName, _, roundOK := dst.BlockStateByID(resolvedID)
		if !roundOK || gotName != fbName {
			t.Fatalf("v%d BlockStateByID(%d) = (%q, %v), want %q", dst.Protocol(), resolvedID, gotName, roundOK, fbName)
		}
		blockID, blockFB, _, blockOK := dst.ResolveBlock(name)
		if !blockOK || blockID < 0 || int(blockID) >= dst.BlockCount() || blockFB != fbName {
			t.Fatalf("v%d ResolveBlock(%q) = (%d, %q, %v), want %q", dst.Protocol(), name, blockID, blockFB, blockOK, fbName)
		}
	}
}

func checkAll777RegistriesResolve(t *testing.T, src, dst *Table) {
	t.Helper()
	typedChecks := []struct {
		reg     string
		count   int
		resolve func(string) (int32, string, bool, bool)
	}{
		{"minecraft:item", src.ItemCount(), dst.ResolveItem},
		{"minecraft:entity_type", src.EntityTypeCount(), dst.ResolveEntityType},
		{"minecraft:worldgen/biome", src.BiomeCount(), dst.ResolveBiome},
		{"minecraft:sound_event", src.SoundEventCount(), dst.ResolveSoundEvent},
		{"minecraft:particle_type", src.ParticleTypeCount(), dst.ResolveParticleType},
		{"minecraft:mob_effect", src.MobEffectCount(), dst.ResolveMobEffect},
		{"minecraft:menu", src.MenuTypeCount(), dst.ResolveMenuType},
		{"minecraft:enchantment", src.EnchantmentCount(), dst.ResolveEnchantment},
		{"minecraft:data_component_type", src.DataComponentTypeCount(), dst.ResolveDataComponentType},
		{"minecraft:block_entity_type", src.BlockEntityTypeCount(), dst.ResolveBlockEntityType},
	}
	for _, tc := range typedChecks {
		for id := range int32(tc.count) {
			name, ok := src.RegistryName(tc.reg, id)
			if !ok {
				t.Fatalf("v777 %s[%d] missing", tc.reg, id)
			}
			gotID, fbName, _, ok := tc.resolve(name)
			if !ok || fbName == "" {
				t.Fatalf("v%d %s resolve(%q) failed", dst.Protocol(), tc.reg, name)
			}
			rev, revOK := dst.RegistryName(tc.reg, gotID)
			if !revOK || rev != fbName {
				t.Fatalf("v%d %s[%d] = (%q, %v), want %q", dst.Protocol(), tc.reg, gotID, rev, revOK, fbName)
			}
		}
	}
	for _, extraReg := range []string{"minecraft:attribute", "minecraft:command_argument_type", "minecraft:game_event"} {
		for id := int32(0); ; id++ {
			name, ok := src.RegistryName(extraReg, id)
			if !ok {
				break
			}
			gotID, fbName, _, ok := dst.ResolveRegistry(extraReg, name)
			if !ok || fbName == "" {
				t.Fatalf("v%d ResolveRegistry(%s, %q) failed", dst.Protocol(), extraReg, name)
			}
			rev, revOK := dst.RegistryName(extraReg, gotID)
			if !revOK || rev != fbName {
				t.Fatalf("v%d %s[%d] = (%q, %v), want %q", dst.Protocol(), extraReg, gotID, rev, revOK, fbName)
			}
		}
	}
}

func TestTargetedFallbackPropertiesAndUnknown(t *testing.T) {
	t775, _ := ForProtocol(775)
	t776, _ := ForProtocol(776)

	for _, tbl := range []*Table{t775, t776} {
		// shelf_mushroom uses default_props waterlogged=false while preserving facing,
		// and honors caller waterlogged override when explicitly provided.
		id, fb, used, ok := tbl.ResolveBlockState("shelf_mushroom", map[string]string{
			"facing":   "east",
			"segments": "3", // non-existent on target dead_brain_coral_wall_fan
		})
		if !ok || !used || fb != "minecraft:dead_brain_coral_wall_fan" {
			t.Fatalf("v%d shelf_mushroom resolve = (%d, %q, %v, %v)", tbl.Protocol(), id, fb, used, ok)
		}
		_, props, _ := tbl.BlockStateByID(id)
		if props["facing"] != "east" || props["waterlogged"] != "false" {
			t.Fatalf("v%d shelf_mushroom props = %v, want facing=east waterlogged=false", tbl.Protocol(), props)
		}

		idOverride, _, _, ok := tbl.ResolveBlockState("minecraft:shelf_mushroom", map[string]string{
			"facing":      "west",
			"waterlogged": "true",
		})
		if !ok {
			t.Fatalf("v%d shelf_mushroom waterlogged override failed", tbl.Protocol())
		}
		_, propsOverride, _ := tbl.BlockStateByID(idOverride)
		if propsOverride["facing"] != "west" || propsOverride["waterlogged"] != "true" {
			t.Fatalf("v%d shelf_mushroom override props = %v", tbl.Protocol(), propsOverride)
		}

		// black_wool_stairs -> blackstone_stairs with stairs properties preserved.
		stID, stFB, stUsed, ok := tbl.ResolveBlockState("black_wool_stairs", map[string]string{
			"facing":      "south",
			"half":        "top",
			"shape":       "inner_left",
			"waterlogged": "true",
		})
		if !ok || !stUsed || stFB != "minecraft:blackstone_stairs" {
			t.Fatalf("v%d black_wool_stairs = (%d, %q, %v, %v)", tbl.Protocol(), stID, stFB, stUsed, ok)
		}
		_, stProps, _ := tbl.BlockStateByID(stID)
		if stProps["facing"] != "south" || stProps["half"] != "top" || stProps["shape"] != "inner_left" || stProps["waterlogged"] != "true" {
			t.Fatalf("v%d black_wool_stairs props = %v", tbl.Protocol(), stProps)
		}

		// Invalid properties on existing block clamp cleanly on ResolveBlockState, while BlockStateID rejects.
		if _, ok := tbl.BlockStateID("minecraft:stone", map[string]string{"bogus": "1"}); ok {
			t.Fatalf("v%d BlockStateID should reject bogus property", tbl.Protocol())
		}
		stoneID, stoneFB, stoneUsed, ok := tbl.ResolveBlockState("minecraft:stone", map[string]string{"bogus": "1"})
		wantStone, _ := tbl.DefaultBlockStateID("minecraft:stone")
		if !ok || !stoneUsed || stoneFB != "minecraft:stone" || stoneID != wantStone {
			t.Fatalf("v%d ResolveBlockState stone clamp = (%d, %q, %v, %v), want %d", tbl.Protocol(), stoneID, stoneFB, stoneUsed, ok, wantStone)
		}

		// Completely unknown block/item/registry return ok=false.
		if _, _, _, ok := tbl.ResolveBlockState("minecraft:no_such_block_ever", nil); ok {
			t.Fatalf("v%d unknown ResolveBlockState should fail", tbl.Protocol())
		}
		if _, _, _, ok := tbl.ResolveBlock("minecraft:no_such_block_ever"); ok {
			t.Fatalf("v%d unknown ResolveBlock should fail", tbl.Protocol())
		}
		if _, _, _, ok := tbl.ResolveItem("minecraft:no_such_item_ever"); ok {
			t.Fatalf("v%d unknown ResolveItem should fail", tbl.Protocol())
		}
	}

	// Specific v775 26.1.2-missing entries check: straw_bed, poplar_door, golden_dandelion, sulfur.
	bedID, bedFB, bedUsed, ok := t775.ResolveBlockState("straw_bed", map[string]string{
		"facing":   "east",
		"occupied": "true",
		"part":     "head",
	})
	if !ok || !bedUsed || bedFB != "minecraft:yellow_bed" {
		t.Fatalf("v775 straw_bed = (%d, %q, %v, %v)", bedID, bedFB, bedUsed, ok)
	}
	_, bedProps, _ := t775.BlockStateByID(bedID)
	if bedProps["facing"] != "east" || bedProps["occupied"] != "true" || bedProps["part"] != "head" {
		t.Fatalf("v775 straw_bed props = %v", bedProps)
	}

	doorID, doorFB, doorUsed, ok := t775.ResolveBlockState("poplar_door", map[string]string{
		"facing":  "west",
		"half":    "upper",
		"hinge":   "right",
		"open":    "true",
		"powered": "true",
	})
	if !ok || !doorUsed || doorFB != "minecraft:oak_door" {
		t.Fatalf("v775 poplar_door = (%d, %q, %v, %v)", doorID, doorFB, doorUsed, ok)
	}
	_, doorProps, _ := t775.BlockStateByID(doorID)
	if doorProps["facing"] != "west" || doorProps["half"] != "upper" || doorProps["hinge"] != "right" || doorProps["open"] != "true" || doorProps["powered"] != "true" {
		t.Fatalf("v775 poplar_door props = %v", doorProps)
	}

	if _, fb, used, ok := t775.ResolveItem("golden_dandelion"); !ok || used || fb != "minecraft:golden_dandelion" {
		t.Fatalf("v775 golden_dandelion should resolve natively: (%q, %v, %v)", fb, used, ok)
	}
	if _, fb, used, ok := t775.ResolveItem("red_cushion"); !ok || !used || fb != "minecraft:red_carpet" {
		t.Fatalf("v775 red_cushion item fallback = (%q, %v, %v), want minecraft:red_carpet", fb, used, ok)
	}
	if _, fb, used, ok := t775.ResolveBlock("sulfur"); !ok || !used || fb == "" {
		t.Fatalf("v775 sulfur block fallback failed: (%q, %v, %v)", fb, used, ok)
	}
}

func TestHasTagAcrossProtocols(t *testing.T) {
	if (*Table)(nil).HasTag("minecraft:block", "minecraft:logs") {
		t.Fatal("nil *Table.HasTag should return false")
	}
	for _, proto := range []int32{775, 776, 777, 778, 779} {
		tbl, ok := ForProtocol(proto)
		if !ok {
			t.Fatalf("missing table for proto %d", proto)
		}
		if !tbl.HasTag("block", "logs") {
			t.Fatalf("v%d HasTag(block, logs) = false, want true", proto)
		}
		if !tbl.HasTag("minecraft:block", "#minecraft:leaves") {
			t.Fatalf("v%d HasTag(minecraft:block, #minecraft:leaves) = false, want true", proto)
		}
		if !tbl.HasTag("block", "mineable/pickaxe") {
			t.Fatalf("v%d HasTag(block, mineable/pickaxe) = false, want true", proto)
		}
		if tbl.HasTag("block", "definitely_not_a_real_tag_xyz") {
			t.Fatalf("v%d HasTag(unknown tag) = true, want false", proto)
		}
		if tbl.HasTag("unknown_registry", "logs") {
			t.Fatalf("v%d HasTag(unknown registry) = true, want false", proto)
		}
	}
}

func TestDeepFreezeFallbacksFrom778(t *testing.T) {
	t778, ok := ForProtocol(778)
	if !ok {
		t.Fatal("missing table v778")
	}
	t777, ok := ForProtocol(777)
	if !ok {
		t.Fatal("missing table v777")
	}

	targetProtos := []int32{775, 776, 777}
	// Verify every block added in v778 (missing in v777) resolves in v775, v776, and v777.
	missingBlocks := 0
	for id := range int32(t778.BlockCount()) {
		name, ok := t778.BlockName(id)
		if !ok {
			t.Fatalf("v778 BlockName(%d) failed", id)
		}
		if _, exists := t777.BlockID(name); exists {
			continue
		}
		missingBlocks++
		for _, proto := range targetProtos {
			dst, _ := ForProtocol(proto)
			bid, fbName, used, ok := dst.ResolveBlock(name)
			if !ok || !used || fbName == "" {
				t.Fatalf("v%d ResolveBlock(%q) = (%d, %q, %v, %v)", proto, name, bid, fbName, used, ok)
			}
			if gotName, revOK := dst.BlockName(bid); !revOK || gotName != fbName {
				t.Fatalf("v%d BlockName(%d) = (%q, %v), want %q", proto, bid, gotName, revOK, fbName)
			}
			sid, sFB, sUsed, sOK := dst.ResolveBlockState(name, nil)
			if !sOK || !sUsed || sFB != fbName {
				t.Fatalf("v%d ResolveBlockState(%q) = (%d, %q, %v, %v), want %q", proto, name, sid, sFB, sUsed, sOK, fbName)
			}
		}
	}
	if missingBlocks != 25 {
		t.Fatalf("expected 25 Deep Freeze blocks, found %d", missingBlocks)
	}

	regs := []struct {
		name      string
		wantCount int
	}{
		{"minecraft:item", 28},
		{"minecraft:entity_type", 2},
		{"minecraft:mob_effect", 1},
		{"minecraft:potion", 2},
		{"minecraft:particle_type", 1},
		{"minecraft:worldgen/biome", 1},
		{"minecraft:sound_event", 59},
	}
	for _, rc := range regs {
		missing := 0
		for id := int32(0); ; id++ {
			name, ok := t778.RegistryName(rc.name, id)
			if !ok {
				break
			}
			if _, exists := t777.RegistryID(rc.name, name); exists {
				continue
			}
			missing++
			for _, proto := range targetProtos {
				dst, _ := ForProtocol(proto)
				rid, fbName, used, ok := dst.ResolveRegistry(rc.name, name)
				if !ok || !used || fbName == "" {
					t.Fatalf("v%d ResolveRegistry(%s, %q) = (%d, %q, %v, %v)", proto, rc.name, name, rid, fbName, used, ok)
				}
				if gotName, revOK := dst.RegistryName(rc.name, rid); !revOK || gotName != fbName {
					t.Fatalf("v%d %s[%d] = (%q, %v), want %q", proto, rc.name, rid, gotName, revOK, fbName)
				}
			}
		}
		if missing != rc.wantCount {
			t.Fatalf("%s: expected %d Deep Freeze entries, found %d", rc.name, rc.wantCount, missing)
		}
	}
}
