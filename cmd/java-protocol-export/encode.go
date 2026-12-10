package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	magicBlocks = "JAVABLK1\x00"
	magicRegs   = "JAVAREG1\x00"
	magicSync   = "JAVASYN1\x00"
	magicTags   = "JAVATAG1\x00"
	latestProto = 777
)

type exportedMeta struct {
	Version                   string `json:"version"`
	ProtocolVersion           int    `json:"protocol_version"`
	WorldVersion              int    `json:"world_version"`
	DataPackFormat            int    `json:"data_pack_version"`
	ResourcePackFormat        int    `json:"resource_pack_version"`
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

func writeAssets(outDir string, exp *exportPayload) error {
	dataDir := filepath.Join(outDir, "data", fmt.Sprintf("v%d", exp.ProtocolVersion))
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if err := writeCompressed(filepath.Join(dataDir, "blockstates.bin.gz"), encodeBlockStates(exp)); err != nil {
		return err
	}
	if err := writeCompressed(filepath.Join(dataDir, "registries.bin.gz"), encodeRegistries(exp)); err != nil {
		return err
	}
	syncBytes, err := encodeSyncRegistries(exp)
	if err != nil {
		return err
	}
	if err := writeCompressed(filepath.Join(dataDir, "syncregistries.bin.gz"), syncBytes); err != nil {
		return err
	}
	if err := writeCompressed(filepath.Join(dataDir, "tags.bin.gz"), encodeTags(exp)); err != nil {
		return err
	}
	if err := writeProtocolMeta(filepath.Join(dataDir, "meta.json"), exp); err != nil {
		return err
	}
	if exp.ProtocolVersion == latestProto {
		return writeMetaGo(filepath.Join(outDir, "meta_generated.go"), exp)
	}
	return nil
}

func writeProtocolMeta(path string, exp *exportPayload) error {
	meta := exportedMeta{
		Version:                   exp.Version,
		ProtocolVersion:           exp.ProtocolVersion,
		WorldVersion:              exp.WorldVersion,
		DataPackFormat:            exp.DataPackVersion,
		ResourcePackFormat:        exp.ResourcePackVersion,
		BlockStateCount:           exp.BlockStateCount,
		BlockCount:                len(exp.Blocks),
		ItemCount:                 len(exp.Registries["minecraft:item"]),
		EntityTypeCount:           len(exp.Registries["minecraft:entity_type"]),
		BiomeCount:                syncCount(exp.Synchronized, "minecraft:worldgen/biome"),
		SoundEventCount:           len(exp.Registries["minecraft:sound_event"]),
		ParticleTypeCount:         len(exp.Registries["minecraft:particle_type"]),
		MobEffectCount:            len(exp.Registries["minecraft:mob_effect"]),
		MenuTypeCount:             len(exp.Registries["minecraft:menu"]),
		EnchantmentCount:          syncCount(exp.Synchronized, "minecraft:enchantment"),
		DataComponentTypeCount:    len(exp.Registries["minecraft:data_component_type"]),
		BlockEntityTypeCount:      len(exp.Registries["minecraft:block_entity_type"]),
		SynchronizedRegistryCount: len(exp.Synchronized),
		TagRegistryCount:          len(exp.Tags),
		EntityDataSerializerCount: len(exp.EntityDataSerializers),
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func writeCompressed(path string, raw []byte) error {
	var buf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := gw.Write(raw); err != nil {
		return err
	}
	if err := gw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func encodeBlockStates(exp *exportPayload) []byte {
	pool, indexMap := buildPropertyPool(exp.Blocks)
	var b bytes.Buffer
	b.WriteString(magicBlocks)
	putUvarint(&b, exp.BlockStateCount)
	putUvarint(&b, len(pool))
	putUvarint(&b, len(exp.Blocks))
	for _, prop := range pool {
		putString(&b, prop.Name)
		putUvarint(&b, len(prop.Values))
		for _, v := range prop.Values {
			putString(&b, v)
		}
	}
	for _, blk := range exp.Blocks {
		putString(&b, blk.Name)
		putUvarint(&b, blk.StartStateID)
		putUvarint(&b, blk.DefaultStateID-blk.StartStateID)
		putUvarint(&b, blk.StateCount)
		putUvarint(&b, len(blk.Properties))
		for _, p := range blk.Properties {
			putUvarint(&b, indexMap[propKey(p)])
		}
	}
	return b.Bytes()
}

func buildPropertyPool(blocks []exportedBlock) ([]exportedProperty, map[string]int) {
	var pool []exportedProperty
	idx := make(map[string]int)
	for _, blk := range blocks {
		for _, p := range blk.Properties {
			k := propKey(p)
			if _, ok := idx[k]; !ok {
				idx[k] = len(pool)
				pool = append(pool, p)
			}
		}
	}
	return pool, idx
}

func propKey(p exportedProperty) string {
	return p.Name + "\x00" + strings.Join(p.Values, "\x00")
}

func encodeRegistries(exp *exportPayload) []byte {
	keys := make([]string, 0, len(exp.Registries))
	for k := range exp.Registries {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var b bytes.Buffer
	b.WriteString(magicRegs)
	putUvarint(&b, len(keys))
	for _, k := range keys {
		entries := exp.Registries[k]
		putString(&b, k)
		putUvarint(&b, len(entries))
		for _, name := range entries {
			putString(&b, name)
		}
	}
	return b.Bytes()
}

func encodeSyncRegistries(exp *exportPayload) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(magicSync)
	putUvarint(&b, len(exp.Synchronized))
	for _, sr := range exp.Synchronized {
		putString(&b, sr.Name)
		putUvarint(&b, len(sr.Entries))
		for _, e := range sr.Entries {
			nbt, err := base64.StdEncoding.DecodeString(e.FallbackNBT)
			if err != nil {
				return nil, fmt.Errorf("%s/%s: invalid fallback nbt base64: %w", sr.Name, e.Name, err)
			}
			putString(&b, e.Name)
			if e.KnownPackCore {
				b.WriteByte(1)
			} else {
				b.WriteByte(0)
			}
			putUvarint(&b, len(nbt))
			b.Write(nbt)
		}
	}
	return b.Bytes(), nil
}

func encodeTags(exp *exportPayload) []byte {
	var b bytes.Buffer
	b.WriteString(magicTags)
	putUvarint(&b, len(exp.Tags))
	for _, tr := range exp.Tags {
		putString(&b, tr.Registry)
		putUvarint(&b, len(tr.Tags))
		for _, t := range tr.Tags {
			putString(&b, t.Name)
			putUvarint(&b, len(t.IDs))
			for _, id := range t.IDs {
				putUvarint(&b, id)
			}
		}
	}
	return b.Bytes()
}

func writeMetaGo(path string, exp *exportPayload) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by cmd/java-protocol-export from Mojang Java %s; DO NOT EDIT.\n\n", exp.Version)
	fmt.Fprintln(&b, "package javadata")
	fmt.Fprintln(&b, "")
	fmt.Fprintln(&b, "const (")
	fmt.Fprintf(&b, "\tMinecraftVersion = %q\n", exp.Version)
	fmt.Fprintf(&b, "\tProtocolVersion = %d\n", exp.ProtocolVersion)
	fmt.Fprintf(&b, "\tWorldVersion = %d\n", exp.WorldVersion)
	fmt.Fprintf(&b, "\tDataPackFormat = %d\n", exp.DataPackVersion)
	fmt.Fprintf(&b, "\tResourcePackFormat = %d\n", exp.ResourcePackVersion)
	fmt.Fprintf(&b, "\tBlockStateCount = %d\n", exp.BlockStateCount)
	fmt.Fprintf(&b, "\tBlockCount = %d\n", len(exp.Blocks))
	fmt.Fprintf(&b, "\tItemCount = %d\n", len(exp.Registries["minecraft:item"]))
	fmt.Fprintf(&b, "\tEntityTypeCount = %d\n", len(exp.Registries["minecraft:entity_type"]))
	fmt.Fprintf(&b, "\tBiomeCount = %d\n", syncCount(exp.Synchronized, "minecraft:worldgen/biome"))
	fmt.Fprintf(&b, "\tSoundEventCount = %d\n", len(exp.Registries["minecraft:sound_event"]))
	fmt.Fprintf(&b, "\tParticleTypeCount = %d\n", len(exp.Registries["minecraft:particle_type"]))
	fmt.Fprintf(&b, "\tMobEffectCount = %d\n", len(exp.Registries["minecraft:mob_effect"]))
	fmt.Fprintf(&b, "\tMenuTypeCount = %d\n", len(exp.Registries["minecraft:menu"]))
	fmt.Fprintf(&b, "\tEnchantmentCount = %d\n", syncCount(exp.Synchronized, "minecraft:enchantment"))
	fmt.Fprintf(&b, "\tDataComponentTypeCount = %d\n", len(exp.Registries["minecraft:data_component_type"]))
	fmt.Fprintf(&b, "\tBlockEntityTypeCount = %d\n", len(exp.Registries["minecraft:block_entity_type"]))
	fmt.Fprintf(&b, "\tSynchronizedRegistryCount = %d\n", len(exp.Synchronized))
	fmt.Fprintf(&b, "\tTagRegistryCount = %d\n", len(exp.Tags))
	fmt.Fprintf(&b, "\tEntityDataSerializerCount = %d\n", len(exp.EntityDataSerializers))
	fmt.Fprintln(&b, ")")

	src, err := format.Source(b.Bytes())
	if err != nil {
		return err
	}
	return os.WriteFile(path, src, 0o644)
}

func syncCount(regs []exportedSyncRegistry, name string) int {
	for _, r := range regs {
		if r.Name == name {
			return len(r.Entries)
		}
	}
	return 0
}

func putUvarint(b *bytes.Buffer, v int) {
	var tmp [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(tmp[:], uint64(v))
	b.Write(tmp[:n])
}

func putString(b *bytes.Buffer, s string) {
	putUvarint(b, len(s))
	b.WriteString(s)
}
