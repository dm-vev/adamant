package javadata

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
)

var supportedProtocols = []int32{775, 776, 777, 778, 779}

type protocolSlot struct {
	once  sync.Once
	table *Table
	err   error
}

var protocolSlots = map[int32]*protocolSlot{
	775: {},
	776: {},
	777: {},
	778: {},
	779: {},
}

// TableMeta holds version and count metadata exported for a Java protocol table.
type TableMeta struct {
	Version                   string `json:"version"`
	ProtocolVersion           int32  `json:"protocol_version"`
	WorldVersion              int32  `json:"world_version"`
	DataPackVersion           int    `json:"data_pack_version"`
	ResourcePackVersion       int    `json:"resource_pack_version"`
	BlockStateCount           int    `json:"block_state_count"`
	BlockCount                int    `json:"block_count"`
	ItemCount                 int    `json:"item_count"`
	EntityTypeCount           int    `json:"entity_type_count"`
	BiomeCount                int    `json:"biome_count"`
	SoundEventCount           int    `json:"sound_event_count"`
	ParticleTypeCount         int    `json:"particle_type_count"`
	MobEffectCount            int    `json:"mob_effect_count"`
	MenuTypeCount             int    `json:"menu_type_count"`
	EnchantmentCount          int    `json:"enchantment_count"`
	DataComponentTypeCount    int    `json:"data_component_type_count"`
	BlockEntityTypeCount      int    `json:"block_entity_type_count"`
	SynchronizedRegistryCount int    `json:"synchronized_registry_count"`
	TagRegistryCount          int    `json:"tag_registry_count"`
	EntityDataSerializerCount int    `json:"entity_data_serializer_count"`
}

// Table holds block-state, registry, synchronized-registry, tag, and fallback
// tables for a single Java Edition protocol version.
type Table struct {
	meta         TableMeta
	blocks       blockTable
	builtinRegs  map[string]*registryIndex
	syncRegs     []syncRegistryData
	syncRegIndex map[string]*registryIndex
	tagRegs      []TagRegistry
	tagIndex     map[string]map[string][]int32
	fallbacks    fallbackTable
}

// Protocols returns the sorted list of supported Java protocol versions.
func Protocols() []int32 {
	return slices.Clone(supportedProtocols)
}

// ForProtocol returns the lazily loaded data Table for proto, or false if
// proto is not supported.
func ForProtocol(proto int32) (*Table, bool) {
	slot, ok := protocolSlots[proto]
	if !ok {
		return nil, false
	}
	slot.once.Do(func() {
		slot.table, slot.err = loadTable(proto)
	})
	if slot.err != nil {
		panic(fmt.Sprintf("javadata v%d: %v", proto, slot.err))
	}
	return slot.table, true
}

// Latest returns the data Table for the latest supported Java protocol (777).
func Latest() *Table {
	t, ok := ForProtocol(ProtocolVersion)
	if !ok {
		panic(fmt.Sprintf("javadata: latest protocol %d missing", ProtocolVersion))
	}
	return t
}

func loadTable(proto int32) (*Table, error) {
	dir := fmt.Sprintf("data/v%d", proto)
	meta, err := loadTableMeta(dir, proto)
	if err != nil {
		return nil, err
	}
	blocks, err := loadBlockStates(dir)
	if err != nil {
		return nil, err
	}
	builtin, err := loadBuiltinRegistries(dir)
	if err != nil {
		return nil, err
	}
	syncRegs, syncIdx, err := loadSyncRegistries(dir)
	if err != nil {
		return nil, err
	}
	tagRegs, tagIdx, err := loadTags(dir)
	if err != nil {
		return nil, err
	}
	fallbacks, err := loadFallbacks(dir)
	if err != nil {
		return nil, err
	}
	return &Table{
		meta:         meta,
		blocks:       blocks,
		builtinRegs:  builtin,
		syncRegs:     syncRegs,
		syncRegIndex: syncIdx,
		tagRegs:      tagRegs,
		tagIndex:     tagIdx,
		fallbacks:    fallbacks,
	}, nil
}

func loadTableMeta(dir string, proto int32) (TableMeta, error) {
	raw, err := dataFS.ReadFile(dir + "/meta.json")
	if err != nil {
		return TableMeta{}, fmt.Errorf("read %s/meta.json: %w", dir, err)
	}
	var meta TableMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return TableMeta{}, fmt.Errorf("decode %s/meta.json: %w", dir, err)
	}
	if meta.ProtocolVersion != proto {
		return TableMeta{}, fmt.Errorf("%s/meta.json: protocol %d != %d", dir, meta.ProtocolVersion, proto)
	}
	return meta, nil
}

// Version returns the exported Minecraft version string (e.g. "26.1.2").
func (t *Table) Version() string { return t.meta.Version }

// Protocol returns the Java protocol version number for this table.
func (t *Table) Protocol() int32 { return t.meta.ProtocolVersion }

// WorldVersion returns the Minecraft world version for this table.
func (t *Table) WorldVersion() int32 { return t.meta.WorldVersion }

// DataPackFormat returns the major data pack format version for this table.
func (t *Table) DataPackFormat() int { return t.meta.DataPackVersion }

// ResourcePackFormat returns the major resource pack format version for this table.
func (t *Table) ResourcePackFormat() int { return t.meta.ResourcePackVersion }

// BlockStateCount returns the total number of network block state IDs in this table.
func (t *Table) BlockStateCount() int { return t.meta.BlockStateCount }

// BlockCount returns the number of registered blocks in this table.
func (t *Table) BlockCount() int { return t.meta.BlockCount }

// ItemCount returns the number of registered items in this table.
func (t *Table) ItemCount() int { return t.meta.ItemCount }

// EntityTypeCount returns the number of registered entity types in this table.
func (t *Table) EntityTypeCount() int { return t.meta.EntityTypeCount }

// BiomeCount returns the number of synchronized biomes in this table.
func (t *Table) BiomeCount() int { return t.meta.BiomeCount }

// SoundEventCount returns the number of registered sound events in this table.
func (t *Table) SoundEventCount() int { return t.meta.SoundEventCount }

// ParticleTypeCount returns the number of registered particle types in this table.
func (t *Table) ParticleTypeCount() int { return t.meta.ParticleTypeCount }

// MobEffectCount returns the number of registered mob effects in this table.
func (t *Table) MobEffectCount() int { return t.meta.MobEffectCount }

// MenuTypeCount returns the number of registered menu types in this table.
func (t *Table) MenuTypeCount() int { return t.meta.MenuTypeCount }

// EnchantmentCount returns the number of synchronized enchantments in this table.
func (t *Table) EnchantmentCount() int { return t.meta.EnchantmentCount }

// DataComponentTypeCount returns the number of registered data component types in this table.
func (t *Table) DataComponentTypeCount() int { return t.meta.DataComponentTypeCount }

// BlockEntityTypeCount returns the number of registered block entity types in this table.
func (t *Table) BlockEntityTypeCount() int { return t.meta.BlockEntityTypeCount }

// SynchronizedRegistryCount returns the number of synchronized registries in this table.
func (t *Table) SynchronizedRegistryCount() int { return t.meta.SynchronizedRegistryCount }

// TagRegistryCount returns the number of tag registries in this table.
func (t *Table) TagRegistryCount() int { return t.meta.TagRegistryCount }

// EntityDataSerializerCount returns the number of entity data serializers in this table.
func (t *Table) EntityDataSerializerCount() int { return t.meta.EntityDataSerializerCount }
