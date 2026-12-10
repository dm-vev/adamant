// Command java-protocol-export compiles Mojang Java registry, block-state,
// synchronized-registry, and tag exports into compact embedded assets for
// protocol/java/internal/javadata.
package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

type exportExpectations struct {
	Version         string
	ProtocolVersion int
	WorldVersion    int
}

func main() {
	input := flag.String("input", "", "JSON export path (or /dev/stdin)")
	outDir := flag.String("out", "", "output javadata directory")
	version := flag.String("version", "", "expected Minecraft version string")
	protocol := flag.Int("protocol", 0, "expected Java protocol version")
	worldVersion := flag.Int("world-version", 0, "expected Minecraft world version")
	flag.Parse()
	if *input == "" || *outDir == "" || flag.NArg() != 0 {
		fatal(errors.New("usage: java-protocol-export -input export.json -out protocol/java/internal/javadata [-version V -protocol P -world-version W]"))
	}
	expect := exportExpectations{
		Version:         *version,
		ProtocolVersion: *protocol,
		WorldVersion:    *worldVersion,
	}
	if err := runWithExpectations(*input, *outDir, expect); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "java-protocol-export:", err)
	os.Exit(1)
}

func run(inputPath, outDir string) error {
	return runWithExpectations(inputPath, outDir, exportExpectations{})
}

func runWithExpectations(inputPath, outDir string, expect exportExpectations) error {
	raw, err := readInput(inputPath)
	if err != nil {
		return err
	}
	var exp exportPayload
	if err := json.Unmarshal(raw, &exp); err != nil {
		return fmt.Errorf("decode export json: %w", err)
	}
	if err := validateExport(&exp, expect); err != nil {
		return err
	}
	return writeAssets(outDir, &exp)
}

func readInput(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(path)
}

func validateExport(exp *exportPayload, expect exportExpectations) error {
	if exp.Version == "" || exp.ProtocolVersion <= 0 || exp.WorldVersion <= 0 {
		return fmt.Errorf("invalid version metadata: ver=%q proto=%d world=%d", exp.Version, exp.ProtocolVersion, exp.WorldVersion)
	}
	if expect.Version != "" && exp.Version != expect.Version {
		return fmt.Errorf("version mismatch: got %q, want %q", exp.Version, expect.Version)
	}
	if expect.ProtocolVersion > 0 && exp.ProtocolVersion != expect.ProtocolVersion {
		return fmt.Errorf("protocol mismatch: got %d, want %d", exp.ProtocolVersion, expect.ProtocolVersion)
	}
	if expect.WorldVersion > 0 && exp.WorldVersion != expect.WorldVersion {
		return fmt.Errorf("world_version mismatch: got %d, want %d", exp.WorldVersion, expect.WorldVersion)
	}
	if err := validateBlocks(exp); err != nil {
		return err
	}
	if err := validateRegistries(exp); err != nil {
		return err
	}
	if err := validateSyncRegistries(exp); err != nil {
		return err
	}
	return validateTags(exp)
}

func validateBlocks(exp *exportPayload) error {
	if len(exp.Blocks) == 0 {
		return errors.New("export has zero blocks")
	}
	nextID := 0
	for i, blk := range exp.Blocks {
		if blk.ID != i {
			return fmt.Errorf("block %q id %d != index %d", blk.Name, blk.ID, i)
		}
		if blk.StartStateID != nextID {
			return fmt.Errorf("block %q start_state_id %d != expected %d", blk.Name, blk.StartStateID, nextID)
		}
		if blk.StateCount <= 0 || blk.DefaultStateID < blk.StartStateID || blk.DefaultStateID >= blk.StartStateID+blk.StateCount {
			return fmt.Errorf("block %q invalid state range [%d, +%d) default %d", blk.Name, blk.StartStateID, blk.StateCount, blk.DefaultStateID)
		}
		prod := 1
		for _, p := range blk.Properties {
			prod *= len(p.Values)
		}
		if prod != blk.StateCount {
			return fmt.Errorf("block %q state count %d != property product %d", blk.Name, blk.StateCount, prod)
		}
		nextID += blk.StateCount
	}
	if nextID != exp.BlockStateCount {
		return fmt.Errorf("summed block states %d != block_state_count %d", nextID, exp.BlockStateCount)
	}
	return nil
}

func validateRegistries(exp *exportPayload) error {
	required := []string{
		"minecraft:block", "minecraft:item", "minecraft:entity_type",
		"minecraft:sound_event", "minecraft:particle_type", "minecraft:mob_effect",
		"minecraft:menu", "minecraft:data_component_type", "minecraft:block_entity_type",
	}
	for _, r := range required {
		if len(exp.Registries[r]) == 0 {
			return fmt.Errorf("missing or empty built-in registry %q", r)
		}
	}
	return nil
}

func validateSyncRegistries(exp *exportPayload) error {
	if len(exp.Synchronized) == 0 {
		return errors.New("missing synchronized registries")
	}
	for _, sr := range exp.Synchronized {
		if len(sr.Entries) == 0 {
			return fmt.Errorf("synchronized registry %q is empty", sr.Name)
		}
		for _, e := range sr.Entries {
			raw, err := base64.StdEncoding.DecodeString(e.FallbackNBT)
			if err != nil {
				return fmt.Errorf("%s/%s: bad base64: %w", sr.Name, e.Name, err)
			}
			if len(raw) == 0 || (raw[0] != 0x0a && raw[0] != 0x09) {
				return fmt.Errorf("%s/%s: unexpected fallback NBT tag type %#x", sr.Name, e.Name, firstByte(raw))
			}
		}
	}
	return nil
}

func validateTags(exp *exportPayload) error {
	if len(exp.Tags) == 0 {
		return errors.New("missing tags")
	}
	for _, tr := range exp.Tags {
		if len(tr.Tags) == 0 {
			return fmt.Errorf("tag registry %q has zero tags", tr.Registry)
		}
	}
	return nil
}

func firstByte(b []byte) byte {
	if len(b) == 0 {
		return 0
	}
	return b[0]
}
