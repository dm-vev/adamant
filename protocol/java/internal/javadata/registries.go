package javadata

type registryIndex struct {
	names []string
	toID  map[string]int32
}

func loadBuiltinRegistries() error {
	r, err := readGzipAsset("data/registries.bin.gz", "JAVAREG1\x00")
	if err != nil {
		return err
	}
	regCount, err := r.uvarint()
	if err != nil {
		return err
	}
	regs := make(map[string]*registryIndex, regCount)
	for range regCount {
		name, err := r.str()
		if err != nil {
			return err
		}
		idx, err := readRegistryIndex(r)
		if err != nil {
			return err
		}
		regs[name] = idx
	}
	builtinRegs = regs
	return nil
}

func readRegistryIndex(r *binReader) (*registryIndex, error) {
	n, err := r.uvarint()
	if err != nil {
		return nil, err
	}
	names := make([]string, n)
	toID := make(map[string]int32, n)
	for i := range n {
		s, err := r.str()
		if err != nil {
			return nil, err
		}
		names[i] = s
		toID[s] = int32(i)
	}
	return &registryIndex{names: names, toID: toID}, nil
}

func builtinID(reg, name string) (int32, bool) {
	ensureLoaded()
	idx := builtinRegs[reg]
	if idx == nil {
		return 0, false
	}
	id, ok := idx.toID[normalizeID(name)]
	return id, ok
}

func builtinName(reg string, id int32) (string, bool) {
	ensureLoaded()
	idx := builtinRegs[reg]
	if idx == nil || id < 0 || int(id) >= len(idx.names) {
		return "", false
	}
	return idx.names[id], true
}

func syncID(reg, name string) (int32, bool) {
	ensureLoaded()
	idx := syncRegIndex[reg]
	if idx == nil {
		return 0, false
	}
	id, ok := idx.toID[normalizeID(name)]
	return id, ok
}

func syncName(reg string, id int32) (string, bool) {
	ensureLoaded()
	idx := syncRegIndex[reg]
	if idx == nil || id < 0 || int(id) >= len(idx.names) {
		return "", false
	}
	return idx.names[id], true
}

// ItemID returns the numeric 26.3 minecraft:item registry ID for name.
func ItemID(name string) (int32, bool) { return builtinID("minecraft:item", name) }

// ItemName returns the minecraft:item identifier for id.
func ItemName(id int32) (string, bool) { return builtinName("minecraft:item", id) }

// EntityTypeID returns the numeric 26.3 minecraft:entity_type registry ID for name.
func EntityTypeID(name string) (int32, bool) { return builtinID("minecraft:entity_type", name) }

// EntityTypeName returns the minecraft:entity_type identifier for id.
func EntityTypeName(id int32) (string, bool) { return builtinName("minecraft:entity_type", id) }

// BiomeID returns the synchronized 26.3 minecraft:worldgen/biome registry ID for name.
func BiomeID(name string) (int32, bool) { return syncID("minecraft:worldgen/biome", name) }

// BiomeName returns the minecraft:worldgen/biome identifier for id.
func BiomeName(id int32) (string, bool) { return syncName("minecraft:worldgen/biome", id) }

// SoundEventID returns the numeric 26.3 minecraft:sound_event registry ID for name.
func SoundEventID(name string) (int32, bool) { return builtinID("minecraft:sound_event", name) }

// SoundEventName returns the minecraft:sound_event identifier for id.
func SoundEventName(id int32) (string, bool) { return builtinName("minecraft:sound_event", id) }

// ParticleTypeID returns the numeric 26.3 minecraft:particle_type registry ID for name.
func ParticleTypeID(name string) (int32, bool) { return builtinID("minecraft:particle_type", name) }

// ParticleTypeName returns the minecraft:particle_type identifier for id.
func ParticleTypeName(id int32) (string, bool) { return builtinName("minecraft:particle_type", id) }

// MobEffectID returns the numeric 26.3 minecraft:mob_effect registry ID for name.
func MobEffectID(name string) (int32, bool) { return builtinID("minecraft:mob_effect", name) }

// MobEffectName returns the minecraft:mob_effect identifier for id.
func MobEffectName(id int32) (string, bool) { return builtinName("minecraft:mob_effect", id) }

// MenuTypeID returns the numeric 26.3 minecraft:menu registry ID for name.
func MenuTypeID(name string) (int32, bool) { return builtinID("minecraft:menu", name) }

// MenuTypeName returns the minecraft:menu identifier for id.
func MenuTypeName(id int32) (string, bool) { return builtinName("minecraft:menu", id) }

// EnchantmentID returns the synchronized 26.3 minecraft:enchantment registry ID for name.
func EnchantmentID(name string) (int32, bool) { return syncID("minecraft:enchantment", name) }

// EnchantmentName returns the minecraft:enchantment identifier for id.
func EnchantmentName(id int32) (string, bool) { return syncName("minecraft:enchantment", id) }

// DataComponentTypeID returns the numeric 26.3 minecraft:data_component_type ID for name.
func DataComponentTypeID(name string) (int32, bool) {
	return builtinID("minecraft:data_component_type", name)
}

// DataComponentTypeName returns the minecraft:data_component_type identifier for id.
func DataComponentTypeName(id int32) (string, bool) {
	return builtinName("minecraft:data_component_type", id)
}

// BlockEntityTypeID returns the numeric 26.3 minecraft:block_entity_type ID for name.
func BlockEntityTypeID(name string) (int32, bool) {
	return builtinID("minecraft:block_entity_type", name)
}

// BlockEntityTypeName returns the minecraft:block_entity_type identifier for id.
func BlockEntityTypeName(id int32) (string, bool) {
	return builtinName("minecraft:block_entity_type", id)
}

// RegistryID looks up an entry ID in any built-in or synchronized 26.3 registry.
func RegistryID(registry, name string) (int32, bool) {
	reg := normalizeID(registry)
	if id, ok := builtinID(reg, name); ok {
		return id, true
	}
	return syncID(reg, name)
}

// RegistryName looks up an entry identifier in any built-in or synchronized 26.3 registry.
func RegistryName(registry string, id int32) (string, bool) {
	reg := normalizeID(registry)
	if name, ok := builtinName(reg, id); ok {
		return name, true
	}
	return syncName(reg, id)
}
