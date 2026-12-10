package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRunExportAndValidation(t *testing.T) {
	tmp := t.TempDir()
	inPath := filepath.Join(tmp, "export.json")
	outDir := filepath.Join(tmp, "javadata")

	payload := sampleExportPayload()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal sample payload: %v", err)
	}
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		t.Fatalf("write input: %v", err)
	}
	if err := run(inPath, outDir); err != nil {
		t.Fatalf("run export: %v", err)
	}
	for _, rel := range []string{
		"meta_generated.go",
		"data/blockstates.bin.gz",
		"data/registries.bin.gz",
		"data/syncregistries.bin.gz",
		"data/tags.bin.gz",
	} {
		info, err := os.Stat(filepath.Join(outDir, rel))
		if err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty %s (err=%v)", rel, err)
		}
	}
}

func TestValidateRejectsWrongVersion(t *testing.T) {
	p := sampleExportPayload()
	p.ProtocolVersion = 776
	if err := validateExport(&p); err == nil {
		t.Fatal("expected version mismatch error")
	}
}

func sampleExportPayload() exportPayload {
	nbt := base64.StdEncoding.EncodeToString([]byte{0x0a, 0x00})
	return exportPayload{
		Version:             "26.3",
		ProtocolVersion:     777,
		WorldVersion:        5023,
		DataPackVersion:     121,
		ResourcePackVersion: 97,
		BlockStateCount:     3,
		EntityDataSerializers: []string{
			"BYTE",
		},
		Blocks: []exportedBlock{
			{Name: "minecraft:air", ID: 0, StartStateID: 0, DefaultStateID: 0, StateCount: 1},
			{
				Name:           "minecraft:button",
				ID:             1,
				StartStateID:   1,
				DefaultStateID: 1,
				StateCount:     2,
				Properties:     []exportedProperty{{Name: "powered", Values: []string{"false", "true"}}},
			},
		},
		Registries: map[string][]string{
			"minecraft:block":               {"minecraft:air", "minecraft:button"},
			"minecraft:item":                {"minecraft:air"},
			"minecraft:entity_type":         {"minecraft:player"},
			"minecraft:sound_event":         {"minecraft:entity.experience_orb.pickup"},
			"minecraft:particle_type":       {"minecraft:flame"},
			"minecraft:mob_effect":          {"minecraft:speed"},
			"minecraft:menu":                {"minecraft:generic_9x3"},
			"minecraft:data_component_type": {"minecraft:custom_data"},
			"minecraft:block_entity_type":   {"minecraft:furnace"},
		},
		Synchronized: []exportedSyncRegistry{
			{
				Name: "minecraft:worldgen/biome",
				Entries: []exportedSyncEntry{
					{Name: "minecraft:plains", KnownPackCore: true, FallbackNBT: nbt},
				},
			},
		},
		Tags: []exportedTagRegistry{
			{
				Registry: "minecraft:block",
				Tags:     []exportedTag{{Name: "minecraft:logs", IDs: []int{0}}},
			},
		},
	}
}
