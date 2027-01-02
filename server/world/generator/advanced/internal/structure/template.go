// Package structure decodes and transforms Java world-generation structure templates.
package structure

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

// LiquidSettings controls ambient-fluid preservation during template placement.
type LiquidSettings uint8

const (
	ApplyWaterlogging LiquidSettings = iota
	IgnoreWaterlogging
)

// ParseLiquidSettings decodes the source codec, including its default.
func ParseLiquidSettings(value any) (LiquidSettings, error) {
	switch value {
	case nil, "apply_waterlogging":
		return ApplyWaterlogging, nil
	case "ignore_waterlogging":
		return IgnoreWaterlogging, nil
	default:
		return ApplyWaterlogging, fmt.Errorf("invalid liquid settings %v", value)
	}
}

// Block is a palette state and a template-relative position. NBT is retained verbatim.
// NativeBlock carries Java state properties stored in native block actors, or an entity adapted to a native block.
type Block struct {
	Pos [3]int32
	// Placement-only batch header. A flattened list pool element starts a new
	// fluid pass here; LiquidSettings applies until the next TemplateStart.
	TemplateStart  bool
	LiquidSettings LiquidSettings
	State          world.BlockState
	NBT            map[string]any
	NativeBlock    world.Block
}

// Entity is an entity record from a Java structure template.
type Entity struct {
	Pos         [3]float64
	BlockPos    [3]int32
	NBT         map[string]any
	Record      int32
	Seed        int64
	SpawnReason string
	// ID preserves the fresh identity allocated by Source-style mob creation.
	// Template descriptors without it use their deterministic placement key.
	ID uuid.UUID
	// Prepared spawns carry complete Source state and their independent RNG.
	SpawnFinalized bool
	EntityRandom   *vanilla.Random
	// Passengers are absolute placement descriptors installed after this vehicle.
	Passengers []Entity
}

// Template is an immutable decoded Java structure template.
// Loaded templates are shared. Treat block states and NBT as read-only even
// in raw placements, which may still refer to maps and slices in the template.
type Template struct {
	Size     [3]int32
	Palettes [][]Block
	Entities []Entity
}

// Load loads a Java structure by its path below data/minecraft/structure, without the .nbt suffix.
func Load(name string) (*Template, error) {
	return loadTemplate(name, false)
}

// LoadOrCreate matches StructureTemplateManager.getOrCreate for a missing resource: Java
// creates a blank template with zero size and no palettes or entities.
func LoadOrCreate(name string) (*Template, error) {
	return loadTemplate(name, true)
}

func loadTemplate(name string, createMissing bool) (*Template, error) {
	name = strings.TrimPrefix(name, "/")
	if strings.Contains(name, "..") || strings.HasSuffix(name, ".nbt") {
		return nil, fmt.Errorf("structure: invalid name %q", name)
	}
	template, err := defaultTemplateCache.load(name, func() (*Template, error) {
		return decodeEmbeddedTemplate(name)
	})
	if err != nil {
		if createMissing && errors.Is(err, fs.ErrNotExist) {
			return &Template{}, nil
		}
		return nil, err
	}
	return template, nil
}
