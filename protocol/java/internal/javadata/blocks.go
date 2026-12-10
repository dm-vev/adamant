package javadata

import (
	"fmt"
	"sort"
)

type blockPropDef struct {
	name   string
	values []string
	index  map[string]int
}

type blockDef struct {
	id         int32
	name       string
	startState int32
	defaultOff int32
	stateCount int32
	props      []int
	defValues  []int
}

type blockTable struct {
	totalStates int
	propPool    []blockPropDef
	blocks      []blockDef
	byName      map[string]int
}

func loadBlockStates(dir string) (blockTable, error) {
	r, err := readGzipAsset(dir+"/blockstates.bin.gz", "JAVABLK1\x00")
	if err != nil {
		return blockTable{}, err
	}
	totalStates, err := r.uvarint()
	if err != nil {
		return blockTable{}, err
	}
	poolLen, err := r.uvarint()
	if err != nil {
		return blockTable{}, err
	}
	blockCount, err := r.uvarint()
	if err != nil {
		return blockTable{}, err
	}
	pool, err := readPropPool(r, poolLen)
	if err != nil {
		return blockTable{}, err
	}
	blocks, byName, err := readBlocks(r, pool, blockCount)
	if err != nil {
		return blockTable{}, err
	}
	return blockTable{totalStates: totalStates, propPool: pool, blocks: blocks, byName: byName}, nil
}

func readPropPool(r *binReader, count int) ([]blockPropDef, error) {
	pool := make([]blockPropDef, count)
	for i := range count {
		name, err := r.str()
		if err != nil {
			return nil, err
		}
		vc, err := r.uvarint()
		if err != nil {
			return nil, err
		}
		vals := make([]string, vc)
		idx := make(map[string]int, vc)
		for j := range vc {
			v, err := r.str()
			if err != nil {
				return nil, err
			}
			vals[j] = v
			idx[v] = j
		}
		pool[i] = blockPropDef{name: name, values: vals, index: idx}
	}
	return pool, nil
}

func readBlocks(r *binReader, pool []blockPropDef, count int) ([]blockDef, map[string]int, error) {
	blocks := make([]blockDef, count)
	byName := make(map[string]int, count)
	for i := range count {
		blk, err := readSingleBlock(r, pool, int32(i))
		if err != nil {
			return nil, nil, err
		}
		blocks[i] = blk
		byName[blk.name] = i
	}
	return blocks, byName, nil
}

func readSingleBlock(r *binReader, pool []blockPropDef, id int32) (blockDef, error) {
	name, err := r.str()
	if err != nil {
		return blockDef{}, err
	}
	start, err := r.uvarint()
	if err != nil {
		return blockDef{}, err
	}
	defOff, err := r.uvarint()
	if err != nil {
		return blockDef{}, err
	}
	stateCount, err := r.uvarint()
	if err != nil {
		return blockDef{}, err
	}
	pc, err := r.uvarint()
	if err != nil {
		return blockDef{}, err
	}
	props := make([]int, pc)
	for j := range pc {
		pi, err := r.uvarint()
		if err != nil {
			return blockDef{}, err
		}
		if pi < 0 || pi >= len(pool) {
			return blockDef{}, fmt.Errorf("invalid property pool index %d for %s", pi, name)
		}
		props[j] = pi
	}
	return blockDef{
		id:         id,
		name:       name,
		startState: int32(start),
		defaultOff: int32(defOff),
		stateCount: int32(stateCount),
		props:      props,
		defValues:  decodeRadix(defOff, props, pool),
	}, nil
}

func decodeRadix(offset int, props []int, pool []blockPropDef) []int {
	if len(props) == 0 {
		return nil
	}
	out := make([]int, len(props))
	rem := offset
	for i := len(props) - 1; i >= 0; i-- {
		base := len(pool[props[i]].values)
		out[i] = rem % base
		rem /= base
	}
	return out
}

// BlockStateID resolves a Java block identifier and optional property overrides
// into its network block state ID in this table. Properties omitted from props
// use the block's default state value; unknown properties or invalid values
// return false.
func (t *Table) BlockStateID(name string, props map[string]string) (int32, bool) {
	bi, ok := t.blocks.byName[normalizeID(name)]
	if !ok {
		return 0, false
	}
	blk := &t.blocks.blocks[bi]
	if len(props) == 0 {
		return blk.startState + blk.defaultOff, true
	}
	return t.computeBlockStateID(blk, props)
}

func (t *Table) computeBlockStateID(blk *blockDef, props map[string]string) (int32, bool) {
	matched := 0
	offset := 0
	for i, pi := range blk.props {
		p := &t.blocks.propPool[pi]
		vi := blk.defValues[i]
		if raw, set := props[p.name]; set {
			idx, ok := p.index[raw]
			if !ok {
				return 0, false
			}
			vi = idx
			matched++
		}
		offset = offset*len(p.values) + vi
	}
	if matched != len(props) {
		return 0, false
	}
	return blk.startState + int32(offset), true
}

// DefaultBlockStateID returns the default block state ID for a block name in this table.
func (t *Table) DefaultBlockStateID(name string) (int32, bool) {
	return t.BlockStateID(name, nil)
}

// BlockStateByID resolves a network block state ID back to its block name and
// full property map in this table. Blocks without properties yield nil props.
func (t *Table) BlockStateByID(id int32) (string, map[string]string, bool) {
	if id < 0 || int(id) >= t.blocks.totalStates {
		return "", nil, false
	}
	idx := sort.Search(len(t.blocks.blocks), func(i int) bool {
		b := &t.blocks.blocks[i]
		return b.startState+b.stateCount > id
	})
	if idx >= len(t.blocks.blocks) {
		return "", nil, false
	}
	blk := &t.blocks.blocks[idx]
	if len(blk.props) == 0 {
		return blk.name, nil, true
	}
	vals := decodeRadix(int(id-blk.startState), blk.props, t.blocks.propPool)
	out := make(map[string]string, len(blk.props))
	for i, pi := range blk.props {
		p := &t.blocks.propPool[pi]
		out[p.name] = p.values[vals[i]]
	}
	return blk.name, out, true
}

// BlockStateRange returns the identifier, first state ID, and state count for blockID.
func (t *Table) BlockStateRange(blockID int32) (name string, startState, stateCount int32, ok bool) {
	if blockID < 0 || int(blockID) >= len(t.blocks.blocks) {
		return "", 0, 0, false
	}
	blk := &t.blocks.blocks[blockID]
	return blk.name, blk.startState, blk.stateCount, true
}

// BlockID returns the numeric registry ID of a block in minecraft:block.
func (t *Table) BlockID(name string) (int32, bool) {
	i, ok := t.blocks.byName[normalizeID(name)]
	return int32(i), ok
}

// BlockName returns the identifier of a block by its numeric minecraft:block ID.
func (t *Table) BlockName(id int32) (string, bool) {
	if id < 0 || int(id) >= len(t.blocks.blocks) {
		return "", false
	}
	return t.blocks.blocks[id].name, true
}

// BlockStateID resolves a Java block identifier and optional property overrides
// into its 26.3 network block state ID. Properties omitted from props use the
// block's default state value; unknown properties or invalid values return false.
func BlockStateID(name string, props map[string]string) (int32, bool) {
	return Latest().BlockStateID(name, props)
}

// DefaultBlockStateID returns the default 26.3 block state ID for a block name.
func DefaultBlockStateID(name string) (int32, bool) {
	return Latest().DefaultBlockStateID(name)
}

// BlockStateByID resolves a 26.3 network block state ID back to its block name
// and full property map. Blocks without properties yield nil props.
func BlockStateByID(id int32) (string, map[string]string, bool) {
	return Latest().BlockStateByID(id)
}

// BlockID returns the numeric registry ID of a block in minecraft:block.
func BlockID(name string) (int32, bool) {
	return Latest().BlockID(name)
}

// BlockName returns the identifier of a block by its numeric minecraft:block ID.
func BlockName(id int32) (string, bool) {
	return Latest().BlockName(id)
}
