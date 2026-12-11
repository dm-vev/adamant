package structure

import (
	"fmt"
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// Rotation is a clockwise rotation around the template origin, viewed from above.
type Rotation = world.StructureRotation

const (
	None               = world.StructureRotationNone
	Clockwise90        = world.StructureRotationClockwise90
	Clockwise180       = world.StructureRotationClockwise180
	CounterClockwise90 = world.StructureRotationCounterClockwise90
)

// Mirror matches Java StructurePlaceSettings.Mirror.
type Mirror = world.StructureMirror

const (
	NoMirror  = world.StructureMirrorNone
	LeftRight = world.StructureMirrorLeftRight // invert Z
	FrontBack = world.StructureMirrorFrontBack // invert X
)

// Bounds is an inclusive world-space clip cuboid.
type Bounds struct{ Min, Max [3]int32 }

// TransformPosition applies mirror first and then rotation, both around the origin.
func TransformPosition(pos [3]int32, mirror Mirror, rotation Rotation) [3]int32 {
	x, y, z := pos[0], pos[1], pos[2]
	switch mirror {
	case LeftRight:
		z = -z
	case FrontBack:
		x = -x
	}
	switch rotation {
	case Clockwise90:
		return [3]int32{-z, y, x}
	case Clockwise180:
		return [3]int32{-x, y, -z}
	case CounterClockwise90:
		return [3]int32{z, y, -x}
	default:
		return [3]int32{x, y, z}
	}
}

// ProcessContext provides the stable template-space and world-space coordinates and deterministic placement seed.
type ProcessContext struct {
	Origin, Position, RelativePosition [3]int32
	BlockIndex                         int
	Seed                               int64
	Rotation                           Rotation
	Mirror                             Mirror
}

// Processor implements one Java template processor. EvaluatesEntirePieceState
// disables Java's initial chunk-local filtering before per-block processing.
type Processor struct {
	Process func(ProcessContext, Block) (block Block, keep bool, err error)
	// finalize runs after every per-block processor, before state transforms and clipping.
	// Original palette indices avoid copying complete contexts for surviving records.
	finalize                  func(ProcessContext, []Block, []int, []Block) ([]Block, error)
	EvaluatesEntirePieceState bool
}

func processor(fn func(ProcessContext, Block) (Block, bool, error)) Processor {
	return Processor{Process: fn}
}

// Placement contains transformed records and generation-time updates associated with them.
type Placement struct {
	Blocks               []Block
	Entities             []Entity
	PostProcessing       []cube.Pos
	ScheduledTicks       []chunk.ScheduledTick
	StructurePieceWrites bool
	// TemplateUpdateFlags identifies the exact source setBlock flags for a
	// template placement. Zero means the placement is not a template pass.
	TemplateUpdateFlags int
	// TemplateKnownShape mirrors StructurePlaceSettings.knownShape; true
	// placements deliberately skip the immediate shape update.
	TemplateKnownShape bool
	// PostShapeBlocks and PostShapeEntities are data-marker effects produced
	// only after a TemplateStructurePiece's immediate shape phase.
	PostShapeBlocks   []Block
	PostShapeEntities []Entity
	// BeyondChunk marks a piece that only the chunk holding its centre
	// places, writing into the chunks around it, as RuinedPortalPiece does.
	BeyondChunk bool
}

// Place selects one palette, transforms block positions, processes records in order,
// then transforms states and applies the final clip. As in Java, processors marked
// EvaluatesEntirePieceState disable the earlier chunk-local processing filter.
// The origin is the world position of the untransformed template origin; bounds are inclusive.
func (t *Template) Place(palette int, origin [3]int32, rotation Rotation, mirror Mirror, clip Bounds, seed int64, processors ...Processor) (Placement, error) {
	return t.place(palette, origin, rotation, mirror, clip, seed, true, processors...)
}

// PlaceBlocks places only palette blocks, avoiding entity transformation for preview generation.
func (t *Template) PlaceBlocks(palette int, origin [3]int32, rotation Rotation, mirror Mirror, clip Bounds, seed int64, processors ...Processor) (Placement, error) {
	return t.place(palette, origin, rotation, mirror, clip, seed, false, processors...)
}

type placeScratch struct {
	blocks  []Block
	indices []int
}

const maxPooledPlaceBlocksCap = 16384

var placeScratchPool = sync.Pool{New: func() any { return &placeScratch{} }}

func releasePlaceScratch(scratch *placeScratch, work []Block, originalIndices []int) {
	clear(work)
	if cap(work) <= maxPooledPlaceBlocksCap {
		scratch.blocks = work[:0]
	} else {
		scratch.blocks = nil
	}
	if cap(originalIndices) <= maxPooledPlaceBlocksCap {
		scratch.indices = originalIndices[:0]
	} else {
		scratch.indices = nil
	}
	placeScratchPool.Put(scratch)
}

func finalizePlacedBlocks(work []Block, clip Bounds, mirror Mirror, rotation Rotation) ([]Block, error) {
	noTransform := mirror == NoMirror && rotation == None
	placed := work[:0]
	for _, block := range work {
		if !inside(block.Pos, clip) {
			continue
		}
		if !noTransform {
			block.State = world.TransformState(block.State, mirror, rotation)
		}
		nativeBlock, adapted, err := NativeBlockForState(block.State)
		if err != nil {
			return nil, fmt.Errorf("structure state at %v: %w", block.Pos, err)
		}
		if adapted {
			block.NativeBlock = nativeBlock
		} else if stateDerivedActor(block.NativeBlock) {
			block.NativeBlock = nil
		}
		placed = append(placed, block)
	}
	return placed, nil
}

func (t *Template) place(palette int, origin [3]int32, rotation Rotation, mirror Mirror, clip Bounds, seed int64, includeEntities bool, processors ...Processor) (Placement, error) {
	if len(t.Palettes) == 0 {
		return Placement{}, nil
	}
	if palette < 0 || palette >= len(t.Palettes) {
		return Placement{}, fmt.Errorf("structure: palette %d outside [0,%d)", palette, len(t.Palettes))
	}
	processEntirePiece, hasFinalizer := false, false
	for _, processor := range processors {
		processEntirePiece = processEntirePiece || processor.EvaluatesEntirePieceState
		hasFinalizer = hasFinalizer || processor.finalize != nil
	}
	scratch := placeScratchPool.Get().(*placeScratch)
	work := scratch.blocks[:0]
	var originalIndices []int
	if hasFinalizer {
		originalIndices = scratch.indices[:0]
	}
	defer func() { releasePlaceScratch(scratch, work, originalIndices) }()

	srcBlocks := t.Palettes[palette]
	if processEntirePiece && cap(work) < len(srcBlocks) {
		work = make([]Block, 0, len(srcBlocks))
	}
	if hasFinalizer && cap(originalIndices) < len(srcBlocks) {
		originalIndices = make([]int, 0, len(srcBlocks))
	}
	for blockIndex, source := range srcBlocks {
		pos := TransformPosition(source.Pos, mirror, rotation)
		for axis := range 3 {
			pos[axis] += origin[axis]
		}
		if !processEntirePiece && !inside(pos, clip) {
			continue
		}
		block := source
		block.Pos = pos
		ctx := ProcessContext{
			Origin: origin, Position: pos, RelativePosition: source.Pos, BlockIndex: blockIndex,
			Seed: seed, Rotation: rotation, Mirror: mirror,
		}
		keep := true
		for _, processor := range processors {
			if processor.Process == nil {
				continue
			}
			ctx.Position = block.Pos
			var err error
			block, keep, err = processor.Process(ctx, block)
			if err != nil {
				return Placement{}, fmt.Errorf("structure processor at %v: %w", ctx.Position, err)
			}
			if !keep {
				break
			}
		}
		if keep {
			work = append(work, block)
			if hasFinalizer {
				originalIndices = append(originalIndices, blockIndex)
			}
		}
	}
	for _, processor := range processors {
		if processor.finalize != nil {
			var err error
			ctx := ProcessContext{Origin: origin, Seed: seed, Rotation: rotation, Mirror: mirror}
			work, err = processor.finalize(ctx, srcBlocks, originalIndices, work)
			if err != nil {
				return Placement{}, fmt.Errorf("structure finalizer at %v: %w", origin, err)
			}
		}
	}
	placed, err := finalizePlacedBlocks(work, clip, mirror, rotation)
	if err != nil {
		return Placement{}, err
	}
	var out Placement
	if len(placed) > 0 {
		out.Blocks = make([]Block, len(placed))
		copy(out.Blocks, placed)
	}
	if includeEntities {
		out.Entities = t.PlaceEntities(origin, rotation, mirror, clip, seed)
	}
	return out, nil
}

// PlaceEntities transforms only entity records and clips them to a world-space box.
// It is useful for structure pieces whose block records are handled by another generator.
func (t *Template) PlaceEntities(origin [3]int32, rotation Rotation, mirror Mirror, clip Bounds, seed int64) []Entity {
	if len(t.Entities) == 0 {
		return nil
	}
	var out []Entity
	for _, source := range t.Entities {
		bp := TransformPosition(source.BlockPos, mirror, rotation)
		for axis := range 3 {
			bp[axis] += origin[axis]
		}
		if !inside(bp, clip) {
			continue
		}
		e := source
		e.BlockPos = bp
		e.Seed = seed
		x := transformDouble(source.Pos[0], source.Pos[2], mirror, rotation)
		e.Pos = [3]float64{x[0] + float64(origin[0]), source.Pos[1] + float64(origin[1]), x[1] + float64(origin[2])}
		e.NBT = transformEntityNBT(source.NBT, mirror, rotation, e.Pos, bp)
		out = append(out, e)
	}
	return out
}

// EntitiesInBounds returns stored entity records whose block positions are inside the supplied template-space box.
func (t *Template) EntitiesInBounds(bounds Bounds) []Entity {
	out := make([]Entity, 0, len(t.Entities))
	for _, entity := range t.Entities {
		if inside(entity.BlockPos, bounds) {
			out = append(out, entity)
		}
	}
	return out
}

func transformDouble(x, z float64, mirror Mirror, rotation Rotation) [2]float64 {
	switch mirror {
	case LeftRight:
		z = 1 - z
	case FrontBack:
		x = 1 - x
	}
	switch rotation {
	case Clockwise90:
		return [2]float64{1 - z, x}
	case Clockwise180:
		return [2]float64{1 - x, 1 - z}
	case CounterClockwise90:
		return [2]float64{z, 1 - x}
	default:
		return [2]float64{x, z}
	}
}
func transformVector(x, z float64, mirror Mirror, rotation Rotation) [2]float64 {
	switch rotation {
	case Clockwise90:
		x, z = -z, x
	case Clockwise180:
		x, z = -x, -z
	case CounterClockwise90:
		x, z = z, -x
	}
	switch mirror {
	case LeftRight:
		z = -z
	case FrontBack:
		x = -x
	}
	return [2]float64{x, z}
}
func inside(p [3]int32, b Bounds) bool {
	for axis := range 3 {
		if p[axis] < b.Min[axis] || p[axis] > b.Max[axis] {
			return false
		}
	}
	return true
}
