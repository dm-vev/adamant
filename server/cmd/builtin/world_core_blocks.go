package builtin

import (
	"fmt"
	"math"
	"strings"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type setBlockCommand struct {
	worldOpCommand
	Position mgl64.Vec3                 `cmd:"pos"`
	Block    blockArgument              `cmd:"block"`
	Mode     cmd.Optional[setBlockMode] `cmd:"mode"`
}
type fillCommand struct {
	worldOpCommand
	From  mgl64.Vec3             `cmd:"from"`
	To    mgl64.Vec3             `cmd:"to"`
	Block blockArgument          `cmd:"block"`
	Mode  cmd.Optional[fillMode] `cmd:"mode"`
}
type fillReplaceCommand struct {
	worldOpCommand
	From    mgl64.Vec3                  `cmd:"from"`
	To      mgl64.Vec3                  `cmd:"to"`
	Block   blockArgument               `cmd:"block"`
	Replace cmd.SubCommand              `cmd:"replace"`
	Filter  cmd.Optional[blockArgument] `cmd:"filter"`
}
type cloneCommand struct {
	worldOpCommand
	Begin       mgl64.Vec3                   `cmd:"begin"`
	End         mgl64.Vec3                   `cmd:"end"`
	Destination mgl64.Vec3                   `cmd:"destination"`
	Mask        cmd.Optional[cloneMaskMode]  `cmd:"maskMode"`
	Clone       cmd.Optional[cloneCloneMode] `cmd:"cloneMode"`
}

type setBlockMode string

func (setBlockMode) Type() string                { return "SetBlockMode" }
func (setBlockMode) Options(cmd.Source) []string { return []string{"destroy", "keep", "replace"} }

type fillMode string

func (fillMode) Type() string { return "FillMode" }
func (fillMode) Options(cmd.Source) []string {
	return []string{"destroy", "hollow", "keep", "outline", "replace"}
}

type cloneMaskMode string

func (cloneMaskMode) Type() string                { return "MaskMode" }
func (cloneMaskMode) Options(cmd.Source) []string { return []string{"replace", "masked"} }

type cloneCloneMode string

func (cloneCloneMode) Type() string                { return "CloneMode" }
func (cloneCloneMode) Options(cmd.Source) []string { return []string{"normal", "force", "move"} }

// boxVolumeWithin computes the inclusive volume of [lo, hi] using int64
// arithmetic and reports whether it is within limit without overflowing.
func boxVolumeWithin(lo, hi cube.Pos, limit int) (int, bool) {
	if limit < 0 {
		return 0, false
	}
	lim := int64(limit)
	dx := int64(hi[0]) - int64(lo[0]) + 1
	dy := int64(hi[1]) - int64(lo[1]) + 1
	dz := int64(hi[2]) - int64(lo[2]) + 1
	if dx <= 0 || dy <= 0 || dz <= 0 || dx > lim || dy > lim || dz > lim {
		return 0, false
	}
	if dx > math.MaxInt64/dy {
		return 0, false
	}
	xy := dx * dy
	if xy > math.MaxInt64/dz {
		return 0, false
	}
	vol := xy * dz
	if vol > lim {
		return 0, false
	}
	return int(vol), true
}

// chunksLoaded reports whether every chunk overlapping the inclusive block box
// [lo, hi] is currently loaded in tx, preventing synchronous chunk generation.
func chunksLoaded(tx *world.Tx, lo, hi cube.Pos) bool {
	if lo[0] > hi[0] || lo[2] > hi[2] {
		return false
	}
	minCX, maxCX := lo[0]>>4, hi[0]>>4
	minCZ, maxCZ := lo[2]>>4, hi[2]>>4
	if minCX < math.MinInt32 || maxCX > math.MaxInt32 || minCZ < math.MinInt32 || maxCZ > math.MaxInt32 {
		return false
	}
	for cx := minCX; cx <= maxCX; cx++ {
		for cz := minCZ; cz <= maxCZ; cz++ {
			if !tx.ChunkLoaded(world.ChunkPos{int32(cx), int32(cz)}) {
				return false
			}
		}
	}
	return true
}

// posAddNoOverflow adds size (non-negative) to base and returns false if any
// axis would overflow int.
func posAddNoOverflow(base, size cube.Pos) (cube.Pos, bool) {
	if base[0] > math.MaxInt-size[0] || base[1] > math.MaxInt-size[1] || base[2] > math.MaxInt-size[2] {
		return cube.Pos{}, false
	}
	return cube.Pos{base[0] + size[0], base[1] + size[1], base[2] + size[2]}, true
}

// commandBox returns the inclusive block box and rejects volumes over Java's limit.
func commandBox(tx *world.Tx, a, b mgl64.Vec3, o *cmd.Output) (lo, hi cube.Pos, volume int, ok bool) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return cube.Pos{}, cube.Pos{}, 0, false
	}
	lo, hi = cube.Min(cube.PosFromVec3(a), cube.PosFromVec3(b)), cube.Max(cube.PosFromVec3(a), cube.PosFromVec3(b))
	limit := tx.World().GameRuleInt("max_block_modifications")
	vol, within := boxVolumeWithin(lo, hi, limit)
	if !within {
		o.Errorf("Too many blocks in the specified area (maximum %d)", limit)
		return lo, hi, 0, false
	}
	return lo, hi, vol, true
}

func isAir(b world.Block) bool {
	name, _ := b.EncodeBlock()
	return name == "minecraft:air"
}

// destroyCommandBlock breaks a block with drops, as Level.destroyBlock(pos, true).
func destroyCommandBlock(tx *world.Tx, pos cube.Pos) {
	if breakable, ok := tx.Block(pos).(block.Breakable); ok && !isAir(tx.Block(pos)) {
		for _, drop := range breakable.BreakInfo().Drops(item.ToolNone{}, nil) {
			tx.AddEntity(tx.World().EntityRegistry().Config().Item(world.EntitySpawnOpts{Position: pos.Vec3Centre()}, drop))
		}
	}
	tx.SetBlock(pos, nil, nil)
}

func (s setBlockCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	b, source, err := commandBlock(tx.World(), string(s.Block))
	if err != nil {
		o.Error(err.Error())
		return
	}
	pos := cube.PosFromVec3(s.Position)
	if pos.OutOfBounds(tx.Range()) {
		o.Error("Cannot place blocks outside of the world")
		return
	}
	if !tx.ChunkLoaded(world.ChunkPosition(pos)) {
		o.Error("That position is not loaded")
		return
	}
	destroyed := false
	switch s.Mode.LoadOr("replace") {
	case "keep":
		if !isAir(tx.Block(pos)) {
			o.Error("Could not set the block")
			return
		}
	case "destroy":
		if !isAir(tx.Block(pos)) {
			destroyCommandBlock(tx, pos)
			destroyed = true
		}
	}
	if sameBlockState(tx.Block(pos), b) {
		if destroyed {
			o.Printf("Changed the block at %d, %d, %d", pos[0], pos[1], pos[2])
			return
		}
		o.Error("Could not set the block")
		return
	}
	tx.SetBlockFromCommand(pos, freshBlockEntity(b), source)
	o.Printf("Changed the block at %d, %d, %d", pos[0], pos[1], pos[2])
}

func (f fillCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	fillBlocks(tx, o, f.From, f.To, string(f.Block), string(f.Mode.LoadOr("replace")), "")
}

func (f fillReplaceCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	fillBlocks(tx, o, f.From, f.To, string(f.Block), "replace", string(f.Filter.LoadOr("")))
}

// fillBlocks ports FillCommand's modes: outline/hollow touch only the shell
// (hollow clears the interior), keep only fills air and destroy drops items.
func fillBlocks(tx *world.Tx, o *cmd.Output, from, to mgl64.Vec3, spec, mode, filter string) {
	if tx == nil || tx.World() == nil {
		o.Error("world unavailable")
		return
	}
	b, source, err := commandBlock(tx.World(), spec)
	if err != nil {
		o.Error(err.Error())
		return
	}
	var match world.Block
	if filter != "" {
		if match, _, err = commandBlock(tx.World(), filter); err != nil {
			o.Error(err.Error())
			return
		}
	}
	lo, hi, _, ok := commandBox(tx, from, to, o)
	if !ok {
		return
	}
	if !chunksLoaded(tx, lo, hi) {
		o.Error("That position is not loaded")
		return
	}
	air, _ := world.BlockByName("minecraft:air", nil)
	airSource := world.BlockState{Name: "minecraft:air"}
	count := 0
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				pos := cube.Pos{x, y, z}
				if pos.OutOfBounds(tx.Range()) {
					continue
				}
				shell := x == lo[0] || x == hi[0] || y == lo[1] || y == hi[1] || z == lo[2] || z == hi[2]
				place, placeSource := b, source
				destroyed := false
				switch mode {
				case "outline":
					if !shell {
						continue
					}
				case "hollow":
					if !shell {
						place, placeSource = air, airSource
					}
				case "keep":
					if !isAir(tx.Block(pos)) {
						continue
					}
				case "destroy":
					if !isAir(tx.Block(pos)) {
						destroyCommandBlock(tx, pos)
						destroyed = true
					}
				}
				if match != nil && !sameBlockState(tx.Block(pos), match) {
					continue
				}
				if sameBlockState(tx.Block(pos), place) {
					if destroyed {
						count++
					}
					continue
				}
				tx.SetBlockFromCommand(pos, freshBlockEntity(place), placeSource)
				count++
			}
		}
	}
	if count == 0 {
		o.Error("No blocks were filled")
		return
	}
	o.Printf("Successfully filled %d block(s)", count)
}

// Run ports CloneCommands: masked skips air, move clears the source and normal
// mode rejects overlapping source and destination regions.
func (c cloneCommand) Run(_ cmd.Source, o *cmd.Output, tx *world.Tx) {
	lo, hi, volume, ok := commandBox(tx, c.Begin, c.End, o)
	if !ok {
		return
	}
	dest := cube.PosFromVec3(c.Destination)
	size := hi.Sub(lo)
	destHi, fits := posAddNoOverflow(dest, size)
	if !fits || dest.OutOfBounds(tx.Range()) || destHi.OutOfBounds(tx.Range()) {
		o.Error("Cannot clone blocks outside of the world")
		return
	}
	if !chunksLoaded(tx, lo, hi) || !chunksLoaded(tx, dest, destHi) {
		o.Error("That position is not loaded")
		return
	}
	mask, mode := c.Mask.LoadOr("replace"), c.Clone.LoadOr("normal")
	overlap := dest[0] <= hi[0] && destHi[0] >= lo[0] && dest[1] <= hi[1] && destHi[1] >= lo[1] && dest[2] <= hi[2] && destHi[2] >= lo[2]
	if mode == "normal" && overlap {
		o.Error("The source and destination can not overlap")
		return
	}
	type cell struct {
		p      cube.Pos
		b      world.Block
		liquid world.Liquid
	}
	cells := make([]cell, 0, volume)
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				p := cube.Pos{x, y, z}
				b := tx.Block(p)
				if mask == "masked" && isAir(b) {
					continue
				}
				liquid, _ := tx.Liquid(p)
				cells = append(cells, cell{p, clonedBlockEntity(b), liquid})
			}
		}
	}
	if mode == "move" {
		for _, v := range cells {
			tx.SetBlock(v.p, nil, &world.SetOpts{DisableLiquidDisplacement: true})
			if v.liquid != nil {
				tx.SetLiquid(v.p, nil)
			}
		}
	}
	for _, v := range cells {
		p := dest.Add(v.p.Sub(lo))
		if p.OutOfBounds(tx.Range()) {
			continue
		}
		if v.liquid == nil {
			if _, has := tx.Liquid(p); has {
				tx.SetLiquid(p, nil)
			}
		}
		tx.SetBlockKnownShape(p, v.b)
		if v.liquid != nil {
			tx.SetLiquid(p, v.liquid)
		}
	}
	if len(cells) == 0 {
		o.Error("No blocks were cloned")
		return
	}
	o.Printf("Successfully cloned %d block(s)", len(cells))
}

// commandBlock parses a Java block argument into its native block and the
// Java state it names, with only the properties the argument gives.
func commandBlock(w *world.World, spec string) (world.Block, world.BlockState, error) {
	name, props, err := parseCommandBlockSpec(spec)
	if err != nil {
		return nil, world.BlockState{}, err
	}
	source := world.BlockState{Name: name, Properties: props}
	state, err := world.ResolveState(w.BlockRegistry(), source)
	if err != nil {
		return nil, world.BlockState{}, err
	}
	b, ok := w.BlockRegistry().BlockByRuntimeID(state.Block)
	if !ok {
		return nil, world.BlockState{}, fmt.Errorf("unknown block %s", name)
	}
	return b, source, nil
}

// freshBlockEntity gives a block with a block entity its own, newly created
// block entity, as Java's EntityBlock.newBlockEntity does for every placed
// block. Registry blocks carry no block entity data, so placing them as-is
// would leave inventories and smelting state uninitialised or shared.
func freshBlockEntity(b world.Block) world.Block {
	if nbter, ok := b.(world.NBTer); ok {
		if fresh, ok := nbter.DecodeNBT(map[string]any{}).(world.Block); ok {
			return fresh
		}
	}
	return b
}

// clonedBlockEntity copies a block's block entity through its NBT, as Java's
// /clone copies the saved block entity, so the copy shares no inventory or
// other state with the original.
func clonedBlockEntity(b world.Block) world.Block {
	if nbter, ok := b.(world.NBTer); ok {
		if copied, ok := world.DecodeNBT(nbter, nbter.EncodeNBT()).(world.Block); ok {
			return copied
		}
	}
	return b
}

// sameBlockState reports whether two blocks are the same block state, which
// is what Java's Level.setBlock compares when deciding nothing changed.
func sameBlockState(a, b world.Block) bool {
	return world.BlockRuntimeID(a) == world.BlockRuntimeID(b)
}
func parseCommandBlockSpec(spec string) (string, map[string]any, error) {
	name := spec
	props := map[string]any{}
	if i := strings.IndexByte(spec, '['); i >= 0 {
		if !strings.HasSuffix(spec, "]") {
			return "", nil, fmt.Errorf("invalid block state")
		}
		name = spec[:i]
		body := spec[i+1 : len(spec)-1]
		if body != "" {
			for _, pair := range strings.Split(body, ",") {
				kv := strings.SplitN(pair, "=", 2)
				if len(kv) != 2 {
					return "", nil, fmt.Errorf("invalid block property %q", pair)
				}
				props[kv[0]] = kv[1]
			}
		}
	}
	if !strings.Contains(name, ":") {
		name = "minecraft:" + name
	}
	return name, props, nil
}
