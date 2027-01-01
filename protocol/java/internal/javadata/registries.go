package javadata

type registryIndex struct {
	names []string
	toID  map[string]int32
}

func loadBuiltinRegistries(dir string) (map[string]*registryIndex, error) {
	r, err := readGzipAsset(dir+"/registries.bin.gz", "JAVAREG1\x00")
	if err != nil {
		return nil, err
	}
	regCount, err := r.uvarint()
	if err != nil {
		return nil, err
	}
	regs := make(map[string]*registryIndex, regCount)
	for range regCount {
		name, err := r.str()
		if err != nil {
			return nil, err
		}
		idx, err := readRegistryIndex(r)
		if err != nil {
			return nil, err
		}
		regs[name] = idx
	}
	return regs, nil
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

func lookupIndexID(m map[string]*registryIndex, reg, name string) (int32, bool) {
	idx := m[reg]
	if idx == nil {
		return 0, false
	}
	id, ok := idx.toID[normalizeID(name)]
	return id, ok
}

func lookupIndexName(m map[string]*registryIndex, reg string, id int32) (string, bool) {
	idx := m[reg]
	if idx == nil || id < 0 || int(id) >= len(idx.names) {
		return "", false
	}
	return idx.names[id], true
}

// ItemID returns the numeric minecraft:item registry ID for name in this table.
func (t *Table) ItemID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:item", name)
}

// ItemName returns the minecraft:item identifier for id in this table.
func (t *Table) ItemName(id int32) (string, bool) {
	return lookupIndexName(t.builtinRegs, "minecraft:item", id)
}

// EntityTypeID returns the numeric minecraft:entity_type registry ID for name in this table.
func (t *Table) EntityTypeID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:entity_type", name)
}

// EntityTypeName returns the minecraft:entity_type identifier for id in this table.
func (t *Table) EntityTypeName(id int32) (string, bool) {
	return lookupIndexName(t.builtinRegs, "minecraft:entity_type", id)
}

// BiomeID returns the synchronized minecraft:worldgen/biome registry ID for name in this table.
func (t *Table) BiomeID(name string) (int32, bool) {
	return lookupIndexID(t.syncRegIndex, "minecraft:worldgen/biome", name)
}

// BiomeName returns the minecraft:worldgen/biome identifier for id in this table.
func (t *Table) BiomeName(id int32) (string, bool) {
	return lookupIndexName(t.syncRegIndex, "minecraft:worldgen/biome", id)
}

// SoundEventID returns the numeric minecraft:sound_event registry ID for name in this table.
func (t *Table) SoundEventID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:sound_event", name)
}

// SoundEventName returns the minecraft:sound_event identifier for id in this table.
func (t *Table) SoundEventName(id int32) (string, bool) {
	return lookupIndexName(t.builtinRegs, "minecraft:sound_event", id)
}

// ParticleTypeID returns the numeric minecraft:particle_type registry ID for name in this table.
func (t *Table) ParticleTypeID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:particle_type", name)
}

// ParticleTypeName returns the minecraft:particle_type identifier for id in this table.
func (t *Table) ParticleTypeName(id int32) (string, bool) {
	return lookupIndexName(t.builtinRegs, "minecraft:particle_type", id)
}

// MobEffectID returns the numeric minecraft:mob_effect registry ID for name in this table.
func (t *Table) MobEffectID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:mob_effect", name)
}

// MobEffectName returns the minecraft:mob_effect identifier for id in this table.
func (t *Table) MobEffectName(id int32) (string, bool) {
	return lookupIndexName(t.builtinRegs, "minecraft:mob_effect", id)
}

// MenuTypeID returns the numeric minecraft:menu registry ID for name in this table.
func (t *Table) MenuTypeID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:menu", name)
}

// MenuTypeName returns the minecraft:menu identifier for id in this table.
func (t *Table) MenuTypeName(id int32) (string, bool) {
	return lookupIndexName(t.builtinRegs, "minecraft:menu", id)
}

// EnchantmentID returns the synchronized minecraft:enchantment registry ID for name in this table.
func (t *Table) EnchantmentID(name string) (int32, bool) {
	return lookupIndexID(t.syncRegIndex, "minecraft:enchantment", name)
}

// EnchantmentName returns the minecraft:enchantment identifier for id in this table.
func (t *Table) EnchantmentName(id int32) (string, bool) {
	return lookupIndexName(t.syncRegIndex, "minecraft:enchantment", id)
}

// DataComponentTypeID returns the numeric minecraft:data_component_type ID for name in this table.
func (t *Table) DataComponentTypeID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:data_component_type", name)
}

// DataComponentTypeName returns the minecraft:data_component_type identifier for id in this table.
func (t *Table) DataComponentTypeName(id int32) (string, bool) {
	return lookupIndexName(t.builtinRegs, "minecraft:data_component_type", id)
}

// BlockEntityTypeID returns the numeric minecraft:block_entity_type ID for name in this table.
func (t *Table) BlockEntityTypeID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:block_entity_type", name)
}

// BlockEntityTypeName returns the minecraft:block_entity_type identifier for id in this table.
func (t *Table) BlockEntityTypeName(id int32) (string, bool) {
	return lookupIndexName(t.builtinRegs, "minecraft:block_entity_type", id)
}

// VillagerTypeID returns the numeric minecraft:villager_type registry ID for name in this table.
func (t *Table) VillagerTypeID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:villager_type", name)
}

// VillagerProfessionID returns the numeric minecraft:villager_profession registry ID for name in this table.
func (t *Table) VillagerProfessionID(name string) (int32, bool) {
	return lookupIndexID(t.builtinRegs, "minecraft:villager_profession", name)
}

// RegistryID looks up an entry ID in any built-in or synchronized registry in this table.
func (t *Table) RegistryID(registry, name string) (int32, bool) {
	reg := normalizeID(registry)
	if id, ok := lookupIndexID(t.builtinRegs, reg, name); ok {
		return id, true
	}
	return lookupIndexID(t.syncRegIndex, reg, name)
}

// RegistryName looks up an entry identifier in any built-in or synchronized registry in this table.
func (t *Table) RegistryName(registry string, id int32) (string, bool) {
	reg := normalizeID(registry)
	if name, ok := lookupIndexName(t.builtinRegs, reg, id); ok {
		return name, true
	}
	return lookupIndexName(t.syncRegIndex, reg, id)
}

// ItemID returns the numeric 26.3 minecraft:item registry ID for name.
func ItemID(name string) (int32, bool) { return Latest().ItemID(name) }

// ItemName returns the minecraft:item identifier for id.
func ItemName(id int32) (string, bool) { return Latest().ItemName(id) }

// EntityTypeID returns the numeric 26.3 minecraft:entity_type registry ID for name.
func EntityTypeID(name string) (int32, bool) { return Latest().EntityTypeID(name) }

// EntityTypeName returns the minecraft:entity_type identifier for id.
func EntityTypeName(id int32) (string, bool) { return Latest().EntityTypeName(id) }

// BiomeID returns the synchronized 26.3 minecraft:worldgen/biome registry ID for name.
func BiomeID(name string) (int32, bool) { return Latest().BiomeID(name) }

// BiomeName returns the minecraft:worldgen/biome identifier for id.
func BiomeName(id int32) (string, bool) { return Latest().BiomeName(id) }

// SoundEventID returns the numeric 26.3 minecraft:sound_event registry ID for name.
func SoundEventID(name string) (int32, bool) { return Latest().SoundEventID(name) }

// SoundEventName returns the minecraft:sound_event identifier for id.
func SoundEventName(id int32) (string, bool) { return Latest().SoundEventName(id) }

// ParticleTypeID returns the numeric 26.3 minecraft:particle_type registry ID for name.
func ParticleTypeID(name string) (int32, bool) { return Latest().ParticleTypeID(name) }

// ParticleTypeName returns the minecraft:particle_type identifier for id.
func ParticleTypeName(id int32) (string, bool) { return Latest().ParticleTypeName(id) }

// MobEffectID returns the numeric 26.3 minecraft:mob_effect registry ID for name.
func MobEffectID(name string) (int32, bool) { return Latest().MobEffectID(name) }

// MobEffectName returns the minecraft:mob_effect identifier for id.
func MobEffectName(id int32) (string, bool) { return Latest().MobEffectName(id) }

// MenuTypeID returns the numeric 26.3 minecraft:menu registry ID for name.
func MenuTypeID(name string) (int32, bool) { return Latest().MenuTypeID(name) }

// MenuTypeName returns the minecraft:menu identifier for id.
func MenuTypeName(id int32) (string, bool) { return Latest().MenuTypeName(id) }

// EnchantmentID returns the synchronized 26.3 minecraft:enchantment registry ID for name.
func EnchantmentID(name string) (int32, bool) { return Latest().EnchantmentID(name) }

// EnchantmentName returns the minecraft:enchantment identifier for id.
func EnchantmentName(id int32) (string, bool) { return Latest().EnchantmentName(id) }

// DataComponentTypeID returns the numeric 26.3 minecraft:data_component_type ID for name.
func DataComponentTypeID(name string) (int32, bool) { return Latest().DataComponentTypeID(name) }

// DataComponentTypeName returns the minecraft:data_component_type identifier for id.
func DataComponentTypeName(id int32) (string, bool) { return Latest().DataComponentTypeName(id) }

// BlockEntityTypeID returns the numeric 26.3 minecraft:block_entity_type ID for name.
func BlockEntityTypeID(name string) (int32, bool) { return Latest().BlockEntityTypeID(name) }

// BlockEntityTypeName returns the minecraft:block_entity_type identifier for id.
func BlockEntityTypeName(id int32) (string, bool) { return Latest().BlockEntityTypeName(id) }

// RegistryID looks up an entry ID in any built-in or synchronized 26.3 registry.
func RegistryID(registry, name string) (int32, bool) { return Latest().RegistryID(registry, name) }

// RegistryName looks up an entry identifier in any built-in or synchronized 26.3 registry.
func RegistryName(registry string, id int32) (string, bool) {
	return Latest().RegistryName(registry, id)
}
