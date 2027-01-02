package world

import (
	"fmt"

	"github.com/dm-vev/adamant/internal/faultcheck"
	"github.com/dm-vev/adamant/server/block/cube"
)

// actorFault is what a column keeps of the panics of the block entity at a
// position: the version of the block entity that panicked, which a block
// entity replacing it does not have.
type actorFault struct {
	version     uint64
	faults      faultCount
	quarantined bool
}

// blockEntityPanicked blames the panic r of a tick of the block entity of
// ref at tick on it, counting it and quarantining the block entity once it
// reached FaultLimit. A block entity replaced before it panicked is not
// counted.
func (w *World) blockEntityPanicked(tick int64, ref blockEntityTickRef, r any) {
	f := newFault(FaultBlockEntity, r)
	f.Pos = ref.pos
	c := w.chunks[chunkPosFromBlockPos(ref.pos)]
	if c == nil || c.tickerBlockEntityVersions[ref.pos] != ref.version {
		w.reportFault(f, quarantineKey{})
		return
	}
	if be, ok := c.BlockEntities[ref.pos]; ok {
		f.Type = blockFaultName(be)
	}
	a := c.faultyActors[ref.pos]
	if a == nil || a.version != ref.version {
		if a != nil {
			w.forgetActor(c, ref.pos)
		}
		if c.faultyActors == nil {
			c.faultyActors = make(map[cube.Pos]*actorFault)
		}
		a = &actorFault{version: ref.version}
		c.faultyActors[ref.pos] = a
	}
	if a.faults.count(&f, tick) {
		a.quarantined = true
	}
	w.reportFault(f, quarantineKey{pos: ref.pos, blockEntity: true})
}

// actorQuarantined reports whether the block entity of ref, in c, is
// quarantined. What c keeps of a block entity since replaced is dropped.
func (w *World) actorQuarantined(c *Column, ref blockEntityTickRef) bool {
	a, ok := c.faultyActors[ref.pos]
	if !ok {
		return false
	}
	if a.version != ref.version {
		w.forgetActor(c, ref.pos)
		return false
	}
	return a.quarantined
}

// forgetActor drops what c keeps of the panics of the block entity at pos,
// taking it out of quarantine.
func (w *World) forgetActor(c *Column, pos cube.Pos) {
	a, ok := c.faultyActors[pos]
	if !ok {
		return
	}
	delete(c.faultyActors, pos)
	if a.quarantined {
		w.release(quarantineKey{pos: pos, blockEntity: true})
	}
}

// blockFaultEntries is how many blocks whose ticks panicked a world keeps
// at most.
const blockFaultEntries = 4096

// blockFault is what a world keeps of the panics of the ticks of the block
// at a position: its name, the type of its scheduled ticks.
type blockFault struct {
	name        string
	faults      faultCount
	quarantined bool
	// seq orders the blocks by their last panic.
	seq uint64
}

// blockFaults holds the blocks whose ticks panicked, by position, at most
// blockFaultEntries of them: the one whose last panic is the oldest is
// forgotten for a new one.
type blockFaults struct {
	m   map[cube.Pos]*blockFault
	seq uint64
}

// quarantined reports whether the block name at pos is quarantined.
func (b *blockFaults) quarantined(pos cube.Pos, name string) bool {
	e := b.m[pos]
	return e != nil && e.quarantined && e.name == name
}

// blockFaultName keeps a second panic in the block's encoder from
// replacing the original panic while it is being reported.
func blockFaultName(b Block) (name string) {
	defer func() {
		if r := recover(); r != nil {
			faultcheck.Report("world block fault name", r)
			name = fmt.Sprintf("%T", b)
		}
	}()
	name, _ = b.EncodeBlock()
	return name
}

// blockFaultType returns the type the world keeps the panics of the block b
// under: the type of its scheduled ticks, so that a block changing its own
// state stays the block that panicked, or its name if the registry does not
// know it. It returns "" for nil.
func (w *World) blockFaultType(b Block) (typ string) {
	if b == nil {
		return ""
	}
	defer func() {
		if r := recover(); r != nil {
			faultcheck.Report("world block fault type", r)
			typ = blockFaultName(b)
		}
	}()
	return scheduledTickType(w.conf.Blocks, b)
}

// blockQuarantined reports whether the block b at pos is quarantined: its
// random ticks, neighbour updates and precipitation are skipped. The
// common path checks len(w.blockFaults.m) first.
func (w *World) blockQuarantined(pos cube.Pos, b Block) bool {
	e := w.blockFaults.m[pos]
	return e != nil && e.quarantined && e.name == w.blockFaultType(b)
}

// blockPanicked blames the panic r of a tick of kind of the block name at
// pos, at tick, on it, counting it and quarantining the block once it
// reached FaultLimit. The panics of the scheduled ticks, random ticks and
// neighbour updates of a block count together.
func (w *World) blockPanicked(kind FaultKind, tick int64, pos cube.Pos, name string, r any) {
	f := newFault(kind, r)
	f.Type, f.Pos = name, pos
	b := &w.blockFaults
	e := b.m[pos]
	if e == nil || e.name != name {
		if e != nil {
			w.forgetBlock(pos)
		}
		if b.m == nil {
			b.m = make(map[cube.Pos]*blockFault)
		}
		if len(b.m) >= blockFaultEntries {
			w.forgetOldestBlock()
		}
		e = &blockFault{name: name}
		b.m[pos] = e
	}
	b.seq++
	e.seq = b.seq
	if e.faults.count(&f, tick) {
		e.quarantined = true
	}
	w.reportFault(f, quarantineKey{pos: pos, name: name})
}

// forgetBlock forgets the panics of the block at pos, taking it out of
// quarantine.
func (w *World) forgetBlock(pos cube.Pos) {
	e, ok := w.blockFaults.m[pos]
	if !ok {
		return
	}
	delete(w.blockFaults.m, pos)
	if e.quarantined {
		w.release(quarantineKey{pos: pos, name: e.name})
	}
}

// forgetOldestBlock forgets the block whose last panic is the oldest.
func (w *World) forgetOldestBlock() {
	var (
		oldest cube.Pos
		seq    uint64
		found  bool
	)
	for pos, e := range w.blockFaults.m {
		if !found || e.seq < seq {
			oldest, seq, found = pos, e.seq, true
		}
	}
	if found {
		w.forgetBlock(oldest)
	}
}

// blockSet forgets the panics of the block at pos once a block of another
// type, b, replaced it. A block changing its own state stays the block that
// panicked.
func (w *World) blockSet(pos cube.Pos, b Block) {
	e, ok := w.blockFaults.m[pos]
	if !ok {
		return
	}
	if w.blockFaultType(b) == e.name {
		return
	}
	w.forgetBlock(pos)
}

// forgetChunk forgets the panics of the blocks and block entities of the
// chunk at pos, which unloads.
func (w *World) forgetChunk(pos ChunkPos) {
	for p := range w.blockFaults.m {
		if chunkPosFromBlockPos(p) == pos {
			delete(w.blockFaults.m, p)
		}
	}
	w.releaseChunk(pos)
}
