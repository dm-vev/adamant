package world

import (
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
)

// RedstoneUpdateCause describes the world event that caused a redstone update to be evaluated.
type RedstoneUpdateCause uint8

const (
	// RedstoneUpdateCauseBlockUpdate means a block or liquid change invalidated nearby redstone.
	RedstoneUpdateCauseBlockUpdate RedstoneUpdateCause = iota
	// RedstoneUpdateCauseScheduledTick means a scheduled redstone tick invalidated a component.
	RedstoneUpdateCauseScheduledTick
	// RedstoneUpdateCauseCompilerRebuild means a redstone compiler rebuild invalidated a component.
	RedstoneUpdateCauseCompilerRebuild
)

// RedstoneUpdate represents a redstone state transition proposed by the world redstone engine. Handlers may cancel
// the event to suppress the proposed mutation and any propagation from that mutation.
type RedstoneUpdate struct {
	// Pos is the block position that will receive the update.
	Pos cube.Pos
	// ChangedNeighbour is the neighbouring block that caused the update, if any.
	ChangedNeighbour cube.Pos
	// HasChangedNeighbour reports whether ChangedNeighbour is set. A zero block position is valid, so callers must not
	// use ChangedNeighbour == cube.Pos{} as an absence check.
	HasChangedNeighbour bool
	// ChangedRedstoneRelevant reports whether ChangedNeighbour was a redstone component before or after the change.
	ChangedRedstoneRelevant bool
	// Source is the original block position that caused this redstone propagation, if known.
	Source cube.Pos
	// HasSource reports whether Source is set.
	HasSource bool
	// SourceRedstoneRelevant reports whether Source was a redstone component
	// before or after the original change. Unlike ChangedRedstoneRelevant,
	// this remains tied to the root change when a wire relays the update.
	SourceRedstoneRelevant bool
	// Before is the block currently at Pos.
	Before Block
	// After is the block that will replace Before, if the update is a block-state update. After is nil for updates
	// that perform side effects instead of replacing the block.
	After Block
	// OldPower is the last redstone power observed by the engine at Pos.
	OldPower int
	// NewPower is the redstone power observed by the engine at Pos for this update.
	NewPower int
	// CurrentTick is the world tick during which the update was evaluated.
	CurrentTick int64
	// Cause identifies why the update was evaluated.
	Cause RedstoneUpdateCause
}

// RedstonePowerSource is implemented by blocks that emit redstone power. The face passed is the face of the source
// block that power is being read from.
type RedstonePowerSource interface {
	RedstonePower(pos cube.Pos, tx *Tx, face cube.Face) int
}

// RedstoneStrongPowerSource is implemented by sources that strongly power blocks from specific faces. Strong power may
// pass through solid blocks, unlike weak redstone wire power.
type RedstoneStrongPowerSource interface {
	RedstoneStrongPower(pos cube.Pos, tx *Tx, face cube.Face) int
}

// RedstoneWeakBlockPowerer may be implemented by sources whose weak output can make an adjacent conductive block
// weakly powered. Weakly powered blocks activate adjacent mechanisms, but do not power adjacent redstone dust.
type RedstoneWeakBlockPowerer interface {
	RedstoneWeaklyPowersBlocks() bool
}

// RedstonePowerRelayer is implemented by redstone wire-like blocks that relay power through a compiled redstone
// network. The returned value is the signal loss when power crosses one relayer edge.
type RedstonePowerRelayer interface {
	RedstoneSignalLoss(pos cube.Pos, tx *Tx) int
}

// RedstonePowerRelayerNeighbourer may be implemented by relayers with non-adjacent connections, such as redstone
// wire stepping up and down block edges.
type RedstonePowerRelayerNeighbourer interface {
	RedstoneRelayerNeighbours(pos cube.Pos, tx *Tx) []cube.Pos
}

// RedstonePowerConsumer is implemented by blocks whose block state changes when their input power changes. The
// returned block is written to the world if changed is true and the redstone update event is not cancelled.
type RedstonePowerConsumer interface {
	RedstonePowerUpdate(pos cube.Pos, tx *Tx, power int) (after Block, changed bool)
}

// RedstoneEdgeConsumer is implemented by blocks whose block state changes only
// when their input power switches on or off, as Java blocks that keep a
// POWERED property do: a door opened by hand stays open until its signal
// changes. oldPower is the power the engine last observed at pos.
type RedstoneEdgeConsumer interface {
	RedstoneEdgeUpdate(pos cube.Pos, tx *Tx, oldPower, newPower int) (after Block, changed bool)
}

// RedstonePowerPostUpdater may be implemented by consumers that need to apply side effects after an uncancelled
// redstone state update, such as syncing the other half of a door.
type RedstonePowerPostUpdater interface {
	RedstonePowerPostUpdate(pos cube.Pos, tx *Tx, before, after Block, oldPower, newPower int)
}

// RedstonePowerAction is implemented by blocks that perform a side effect when their input power changes, such as TNT
// priming on a rising edge. The action is run only if the redstone update event is not cancelled.
type RedstonePowerAction interface {
	RedstonePowerAction(pos cube.Pos, tx *Tx, oldPower, newPower int)
}

// RedstonePowerContextAction may be implemented by action blocks that need the proposed update metadata to distinguish
// self-caused redstone changes from external block updates.
type RedstonePowerContextAction interface {
	RedstonePowerActionUpdate(pos cube.Pos, tx *Tx, update RedstoneUpdate)
}

// RedstoneNonConductive may be implemented by solid redstone blocks that should not conduct strong power.
type RedstoneNonConductive interface {
	RedstoneNonConductive()
}

// redstoneEngine evaluates the immediate-power network and owns transient
type redstoneEdgeSpan struct {
	start, end int
}

type redstoneDirtyEntry struct {
	pos cube.Pos
	d   redstoneDirty
}

// Bedrock circuit components. Stateful capacitors cache inputs and advance on
// a shared clock; other consumers use neighbor updates and scheduled ticks.
type redstoneEngine struct {
	currentTick           int64
	dirty                 map[cube.Pos]redstoneDirty
	dirtyScratch          map[cube.Pos]redstoneDirty
	dirtyByChanged        map[ChunkPos]map[cube.Pos]struct{}
	dirtyByChangedScratch map[ChunkPos]map[cube.Pos]struct{}
	chunkIndex            map[ChunkPos]map[cube.Pos]struct{}
	power                 map[cube.Pos]int
	output                map[cube.Pos]int
	evaluating            map[cube.Pos]struct{}
	suppressedSources     map[cube.Pos]int
	circuits              map[cube.Pos]RedstoneCircuitState
	circuitTraversal      circuitTraversal
	circuitOutputs        map[cube.Pos]Block
	circuitPowers         map[cube.Pos]int
	circuitPowerOutputs   map[cube.Pos]int
	circuitInputs         map[cube.Pos]int
	readingCircuitOutputs bool
	circuitCauses         map[cube.Pos]redstoneDirty
	circuitOutputCauses   map[cube.Pos]redstoneDirty
	producers             map[cube.Pos]redstoneProducer
	pendingProducers      map[cube.Pos]redstoneProducer

	scratchCandidates   []cube.Pos
	scratchDirtyList    []redstoneDirtyEntry
	scratchNodes        []redstoneNode
	scratchSeen         map[cube.Pos]struct{}
	scratchQueue        []cube.Pos
	scratchIndex        map[cube.Pos]int
	scratchEdges        []redstoneEdge
	scratchPowers       []int
	scratchSources      []RedstonePowerSource
	scratchRelayers     []RedstonePowerRelayer
	scratchEdgeSpans    []redstoneEdgeSpan
	scratchGraphQueue   []int
	scratchGroupCached  map[cube.Pos]bool
	scratchRelayersPos  []cube.Pos
	scratchOutPositions []cube.Pos
}

// redstoneDirty records why a position needs redstone evaluation.
type redstoneDirty struct {
	changed                 cube.Pos
	hasChanged              bool
	changedRedstoneRelevant bool
	source                  cube.Pos
	hasSource               bool
	sourceRedstoneRelevant  bool
	cause                   RedstoneUpdateCause
}

// redstoneGraph is the immediate-power network compiled for one engine tick. Edges are signal loss between relayers
// only — never delay, direction locking, or mechanical state — so delayed or directional components stay as graph
// endpoints and drive their own state changes via scheduled ticks or actions.
type redstoneGraph struct {
	nodes []redstoneNode
	edges []redstoneEdge
}

// redstoneNode represents one redstone-relevant block in a compiled graph.
type redstoneNode struct {
	pos    cube.Pos
	source bool
	sink   bool
}

// redstoneEdge connects two graph nodes with a signal-loss weight.
type redstoneEdge struct {
	from, to int
	weight   int
}

// newRedstoneEngine creates a redstone engine initialized at tick.
func newRedstoneEngine(tick int64) *redstoneEngine {
	return &redstoneEngine{
		currentTick: tick,
		dirty:       make(map[cube.Pos]redstoneDirty),
		power:       make(map[cube.Pos]int),
		output:      make(map[cube.Pos]int),
		evaluating:  make(map[cube.Pos]struct{}),
	}
}

// invalidateAround marks pos and its direct neighbours dirty for redstone evaluation.
func (e *redstoneEngine) invalidateAround(pos, changed cube.Pos, cause RedstoneUpdateCause, r cube.Range) {
	e.invalidateAroundWith(pos, redstoneDirty{changed: changed, hasChanged: true, source: changed, hasSource: true, cause: cause}, r)
}

// invalidateAroundBlockChange marks pos and its direct neighbours dirty for a block change.
func (e *redstoneEngine) invalidateAroundBlockChange(pos cube.Pos, before, after Block, cause RedstoneUpdateCause, r cube.Range) {
	d := redstoneDirty{
		changed:                 pos,
		hasChanged:              true,
		changedRedstoneRelevant: isRedstoneRelevant(before) || isRedstoneRelevant(after),
		sourceRedstoneRelevant:  isRedstoneRelevant(before) || isRedstoneRelevant(after),
		source:                  pos,
		hasSource:               true,
		cause:                   cause,
	}
	e.invalidateAroundWith(pos, d, r)
}

// invalidateAroundWith marks pos and its direct neighbours dirty using the same update context.
func (e *redstoneEngine) invalidateAroundWith(pos cube.Pos, d redstoneDirty, r cube.Range) {
	if e == nil || pos.OutOfBounds(r) {
		return
	}
	e.invalidate(pos, d, r)
	pos.Neighbours(func(neighbour cube.Pos) {
		e.invalidate(neighbour, d, r)
	}, r)
}

// invalidate marks a single in-range position dirty for redstone evaluation.
func (e *redstoneEngine) invalidate(pos cube.Pos, d redstoneDirty, r cube.Range) {
	if pos.OutOfBounds(r) {
		return
	}
	if existing, ok := e.dirty[pos]; ok {
		merged := mergeRedstoneDirty(existing, d)
		e.dirty[pos] = merged
		if merged.hasChanged {
			e.trackDirtyChanged(pos, merged.changed)
		}
		return
	}
	e.dirty[pos] = d
	e.trackPos(pos)
	if d.hasChanged {
		e.trackDirtyChanged(pos, d.changed)
	}
}

// mergeRedstoneDirty keeps the strongest cause when multiple invalidations touch the same position before evaluation.
func mergeRedstoneDirty(a, b redstoneDirty) redstoneDirty {
	if a.hasSource && b.hasSource && a.source == b.source {
		a.sourceRedstoneRelevant = a.sourceRedstoneRelevant || b.sourceRedstoneRelevant
		b.sourceRedstoneRelevant = a.sourceRedstoneRelevant
	}
	if redstoneDirtyPriority(b) >= redstoneDirtyPriority(a) {
		b.changedRedstoneRelevant = a.changedRedstoneRelevant || b.changedRedstoneRelevant
		return b
	}
	a.changedRedstoneRelevant = a.changedRedstoneRelevant || b.changedRedstoneRelevant
	return a
}

func redstoneDirtyPriority(d redstoneDirty) int {
	switch d.cause {
	case RedstoneUpdateCauseBlockUpdate:
		return 3
	case RedstoneUpdateCauseScheduledTick:
		return 2
	case RedstoneUpdateCauseCompilerRebuild:
		return 1
	default:
		return 0
	}
}

func (e *redstoneEngine) trackPos(pos cube.Pos) {
	cp := chunkPosFromBlockPos(pos)
	if e.chunkIndex == nil {
		e.chunkIndex = make(map[ChunkPos]map[cube.Pos]struct{})
	}
	m := e.chunkIndex[cp]
	if m == nil {
		m = make(map[cube.Pos]struct{})
		e.chunkIndex[cp] = m
	}
	m[pos] = struct{}{}
}

func (e *redstoneEngine) trackDirtyChanged(pos, changed cube.Pos) {
	cp := chunkPosFromBlockPos(changed)
	if e.dirtyByChanged == nil {
		e.dirtyByChanged = make(map[ChunkPos]map[cube.Pos]struct{})
	}
	m := e.dirtyByChanged[cp]
	if m == nil {
		m = make(map[cube.Pos]struct{})
		e.dirtyByChanged[cp] = m
	}
	m[pos] = struct{}{}
}

// removeChunk drops transient redstone state tied to an unloaded chunk in O(R_chunk).
func (e *redstoneEngine) removeChunk(chunkPos ChunkPos) {
	if e == nil {
		return
	}
	e.circuitTraversal.removeChunk(chunkPos)
	if positions := e.chunkIndex[chunkPos]; len(positions) != 0 {
		for pos := range positions {
			delete(e.dirty, pos)
			delete(e.power, pos)
			delete(e.output, pos)
			delete(e.circuits, pos)
			delete(e.circuitOutputs, pos)
			delete(e.circuitPowers, pos)
			delete(e.producers, pos)
			delete(e.pendingProducers, pos)
			delete(e.circuitPowerOutputs, pos)
			delete(e.circuitCauses, pos)
			delete(e.circuitOutputCauses, pos)
		}
		delete(e.chunkIndex, chunkPos)
	}
	if dirtyPositions := e.dirtyByChanged[chunkPos]; len(dirtyPositions) != 0 {
		for pos := range dirtyPositions {
			if d, ok := e.dirty[pos]; ok && d.hasChanged && chunkPosFromBlockPos(d.changed) == chunkPos {
				delete(e.dirty, pos)
			}
		}
		delete(e.dirtyByChanged, chunkPos)
	}
}

// forget clears cached redstone input and output power for pos.
func (e *redstoneEngine) forget(pos cube.Pos) {
	if e == nil {
		return
	}
	delete(e.power, pos)
	delete(e.output, pos)
	delete(e.evaluating, pos)
}

// dropDirty forgets the positions left to evaluate, as after a panic of
// their evaluation, which they would cause again.
func (e *redstoneEngine) dropDirty() {
	if e != nil {
		clear(e.dirty)
		clear(e.dirtyByChanged)
		clear(e.dirtyScratch)
		clear(e.dirtyByChangedScratch)
		clear(e.pendingProducers)
		clear(e.circuitOutputs)
		clear(e.circuitOutputCauses)
		clear(e.circuitPowerOutputs)
		clear(e.circuitInputs)
		clear(e.evaluating)
		clear(e.suppressedSources)
		e.readingCircuitOutputs = false
	}
}

// swapDirty exchanges e.dirty with the reusable scratch map so each tick
// evaluates a stable snapshot while new invalidations write to e.dirty.
func (e *redstoneEngine) swapDirty() map[cube.Pos]redstoneDirty {
	dirty := e.dirty
	if e.dirtyScratch != nil {
		e.dirty = e.dirtyScratch
		e.dirtyScratch = nil
	} else {
		e.dirty = make(map[cube.Pos]redstoneDirty, len(dirty))
	}
	e.dirtyByChangedScratch = e.dirtyByChanged
	e.dirtyByChanged = nil
	return dirty
}

func (e *redstoneEngine) releaseDirty(dirty map[cube.Pos]redstoneDirty) {
	clear(dirty)
	e.dirtyScratch = dirty
	if e.dirtyByChangedScratch != nil {
		clear(e.dirtyByChangedScratch)
		e.dirtyByChangedScratch = nil
	}
}

// tick evaluates all dirty redstone positions for the current world tick.
func (e *redstoneEngine) tick(tx *Tx, tick int64) {
	if e == nil {
		return
	}
	e.currentTick = tick
	e.tickCircuits(tx, tick)
	if len(e.dirty) == 0 {
		return
	}
	dirty := e.swapDirty()
	defer e.releaseDirty(dirty)

	candidates := e.scratchCandidates[:0]
	for pos, d := range dirty {
		if _, ok := tx.World().blockLoaded(pos); ok {
			candidates = append(candidates, pos)
		} else {
			e.invalidate(pos, d, tx.Range())
		}
	}
	e.scratchCandidates = candidates
	if len(candidates) == 0 {
		return
	}
	slices.SortFunc(candidates, compareBlockPos)

	graph := e.compile(tx, candidates)
	cancelledSources, checkedSources := e.updateGraphSources(tx, graph, dirty)
	previousSuppressed := e.suppressedSources
	e.suppressedSources = cancelledSources
	defer func() {
		e.suppressedSources = previousSuppressed
	}()

	dirtyList := e.scratchDirtyList[:0]
	for pos, d := range dirty {
		dirtyList = append(dirtyList, redstoneDirtyEntry{pos: pos, d: d})
	}
	e.scratchDirtyList = dirtyList
	defer func() {
		clear(dirtyList)
		e.scratchDirtyList = dirtyList[:0]
	}()

	powers := e.graphPower(tx, graph)
	for i, node := range graph.nodes {
		if !node.sink {
			continue
		}
		d := redstoneDirtyContextSlice(dirty, dirtyList, node.pos)
		e.update(tx, node.pos, d, powers[i])
	}
	for _, node := range graph.nodes {
		if !node.source {
			continue
		}
		if _, ok := checkedSources[node.pos]; ok {
			continue
		}
		d := redstoneDirtyContextSlice(dirty, dirtyList, node.pos)
		e.updateSource(tx, node.pos, d)
	}
}

func redstoneDirtyContextSlice(dirty map[cube.Pos]redstoneDirty, list []redstoneDirtyEntry, pos cube.Pos) redstoneDirty {
	if d, ok := dirty[pos]; ok {
		return d
	}
	if len(list) == 1 {
		return list[0].d
	}
	var (
		bestPos  cube.Pos
		best     redstoneDirty
		bestDist int
		ok       bool
	)
	for i := range list {
		dist := redstoneManhattanDistance(pos, list[i].pos)
		if !ok || dist < bestDist || (dist == bestDist && compareBlockPos(list[i].pos, bestPos) < 0) {
			bestPos, best, bestDist, ok = list[i].pos, list[i].d, dist, true
		}
	}
	if !ok {
		return redstoneDirty{changed: pos, hasChanged: true, source: pos, hasSource: true, cause: RedstoneUpdateCauseCompilerRebuild}
	}
	return best
}

// redstoneDirtyContext returns the direct dirty context for pos, or the nearest dirty context that pulled pos into
// the current graph. Graph compilation intentionally includes connected blocks that are not dirty themselves.
func redstoneDirtyContext(dirty map[cube.Pos]redstoneDirty, pos cube.Pos) redstoneDirty {
	if d, ok := dirty[pos]; ok {
		return d
	}
	if len(dirty) == 1 {
		for _, d := range dirty {
			return d
		}
	}
	var (
		bestPos  cube.Pos
		best     redstoneDirty
		bestDist int
		ok       bool
	)
	for dirtyPos, d := range dirty {
		dist := redstoneManhattanDistance(pos, dirtyPos)
		if !ok || dist < bestDist || (dist == bestDist && compareBlockPos(dirtyPos, bestPos) < 0) {
			bestPos, best, bestDist, ok = dirtyPos, d, dist, true
		}
	}
	if !ok {
		return redstoneDirty{changed: pos, hasChanged: true, source: pos, hasSource: true, cause: RedstoneUpdateCauseCompilerRebuild}
	}
	return best
}

// redstoneUpdate builds the public update payload for a dirty context.
func (d redstoneDirty) redstoneUpdate(pos cube.Pos, before Block, oldPower, newPower int, tick int64) RedstoneUpdate {
	return RedstoneUpdate{
		Pos:                     pos,
		ChangedNeighbour:        d.changed,
		HasChangedNeighbour:     d.hasChanged,
		ChangedRedstoneRelevant: d.changedRedstoneRelevant,
		Source:                  d.source,
		HasSource:               d.hasSource,
		SourceRedstoneRelevant:  d.sourceRedstoneRelevant,
		Before:                  before,
		OldPower:                oldPower,
		NewPower:                newPower,
		CurrentTick:             tick,
		Cause:                   d.cause,
	}
}

// propagatedFrom keeps the original source but records the block state that changed during propagation.
func (d redstoneDirty) propagatedFrom(pos cube.Pos) redstoneDirty {
	d.changed = pos
	d.hasChanged = true
	d.changedRedstoneRelevant = true
	return d
}

func redstoneManhattanDistance(a, b cube.Pos) int {
	return abs(a[0]-b[0]) + abs(a[1]-b[1]) + abs(a[2]-b[2])
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// redstoneSortedFaces lists the six cardinal faces in exact compareBlockPos order (Y, Z, X).
var redstoneSortedFaces = [6]cube.Face{
	cube.FaceDown,
	cube.FaceNorth,
	cube.FaceWest,
	cube.FaceEast,
	cube.FaceSouth,
	cube.FaceUp,
}

// redstoneBlockCache caches the last accessed ready column and air runtime ID
// during read-only redstone graph compilation so adjacent block queries avoid
// repeated chunk map lookups and BlockByRuntimeID decoding for air blocks.
type redstoneBlockCache struct {
	w       *World
	airRID  uint32
	ra      cube.Range
	lastPos ChunkPos
	lastCol *Column
	hasLast bool
}

func newRedstoneBlockCache(tx *Tx) redstoneBlockCache {
	w := tx.World()
	return redstoneBlockCache{
		w:      w,
		airRID: w.conf.Blocks.AirRuntimeID(),
		ra:     w.ra,
	}
}

func (c *redstoneBlockCache) nonAir(pos cube.Pos) (Block, bool) {
	if pos.OutOfBounds(c.ra) {
		return nil, false
	}
	cp := ChunkPos{int32(pos[0] >> 4), int32(pos[2] >> 4)}
	col := c.lastCol
	if !c.hasLast || cp != c.lastPos {
		var ok bool
		col, ok = c.w.chunks[cp]
		if !ok || !col.Ready() {
			col = nil
		}
		c.lastPos = cp
		c.lastCol = col
		c.hasLast = true
	}
	if col == nil {
		return nil, false
	}
	rid := col.Block(uint8(pos[0]), int16(pos[1]), uint8(pos[2]), 0)
	if rid == c.airRID {
		return nil, false
	}
	if c.w.conf.Blocks.NBTBlock(rid) {
		if b, ok := col.BlockEntities[pos]; ok {
			col.touch()
			return b, true
		}
	}
	return c.w.conf.Blocks.BlockByRuntimeID(rid)
}

// compile builds a deterministic graph around the candidate positions.
func (e *redstoneEngine) compile(tx *Tx, candidates []cube.Pos) redstoneGraph {
	bc := newRedstoneBlockCache(tx)
	nodes := e.scratchNodes[:0]
	seen := e.scratchSeen
	if seen == nil {
		seen = make(map[cube.Pos]struct{}, len(candidates)*2)
		e.scratchSeen = seen
	} else {
		clear(seen)
	}
	for _, pos := range candidates {
		nodeCount := len(nodes)
		e.compileRegion(tx, &bc, pos, seen, &nodes)
		if len(nodes) == nodeCount {
			e.compileAdjacentRedstone(tx, &bc, pos, seen, &nodes)
		}
	}
	for i := 0; i < len(nodes); i++ {
		e.compileAdjacentRedstone(tx, &bc, nodes[i].pos, seen, &nodes)
	}
	clear(seen)
	slices.SortFunc(nodes, func(a, b redstoneNode) int {
		return compareBlockPos(a.pos, b.pos)
	})
	e.scratchNodes = nodes
	edges := e.compileEdges(tx, &bc, nodes)
	return redstoneGraph{nodes: nodes, edges: edges}
}

// compileAdjacentRedstone adds redstone blocks that can interact with pos directly or through an adjacent conductor.
func (e *redstoneEngine) compileAdjacentRedstone(tx *Tx, bc *redstoneBlockCache, pos cube.Pos, seen map[cube.Pos]struct{}, nodes *[]redstoneNode) {
	ra := bc.ra
	if b, ok := bc.nonAir(pos); ok && e.redstoneBlockMayConduct(tx, pos, b) {
		for _, face := range redstoneSortedFaces {
			neighbour := pos.Side(face)
			if neighbour.OutOfBounds(ra) {
				continue
			}
			if _, visited := seen[neighbour]; visited {
				continue
			}
			if nb, ok := bc.nonAir(neighbour); ok && isRedstoneRelevant(nb) {
				e.compileRegion(tx, bc, neighbour, seen, nodes)
			}
		}
	}
	for _, face := range redstoneSortedFaces {
		neighbour := pos.Side(face)
		if neighbour.OutOfBounds(ra) {
			continue
		}
		b, ok := bc.nonAir(neighbour)
		if !ok {
			continue
		}
		if _, visited := seen[neighbour]; !visited && isRedstoneRelevant(b) {
			e.compileRegion(tx, bc, neighbour, seen, nodes)
		}
		if e.redstoneBlockMayConduct(tx, neighbour, b) {
			for _, cFace := range redstoneSortedFaces {
				conductedNeighbour := neighbour.Side(cFace)
				if conductedNeighbour.OutOfBounds(ra) {
					continue
				}
				if _, visited := seen[conductedNeighbour]; visited {
					continue
				}
				if cb, ok := bc.nonAir(conductedNeighbour); ok && isRedstoneRelevant(cb) {
					e.compileRegion(tx, bc, conductedNeighbour, seen, nodes)
				}
			}
		}
	}
}

// redstoneBlockMayConduct reports whether a block should include its adjacent receivers in graph compilation.
func (e *redstoneEngine) redstoneBlockMayConduct(tx *Tx, pos cube.Pos, b Block) bool {
	if _, ok := b.(RedstoneNonConductive); ok {
		return false
	}
	if diffuser, ok := b.(lightDiffuser); ok && diffuser.LightDiffusionLevel() == 0 {
		return false
	}
	m := b.Model()
	for _, face := range redstoneSortedFaces {
		if m.FaceSolid(pos, face, tx) {
			return true
		}
	}
	return false
}

// compileRegion walks a connected redstone-relevant region into nodes.
func (e *redstoneEngine) compileRegion(tx *Tx, bc *redstoneBlockCache, pos cube.Pos, seen map[cube.Pos]struct{}, nodes *[]redstoneNode) {
	if _, ok := seen[pos]; ok || pos.OutOfBounds(bc.ra) {
		return
	}
	queue := e.scratchQueue[:0]
	queue = append(queue, pos)
	var connBuf [32]cube.Pos
	for head := 0; head < len(queue); head++ {
		p := queue[head]
		if _, ok := seen[p]; ok || p.OutOfBounds(bc.ra) {
			continue
		}
		seen[p] = struct{}{}

		b, ok := bc.nonAir(p)
		if !ok {
			continue
		}
		source, consumer, action, relayer := classifyRedstoneBlock(b)
		if !source && !consumer && !action && !relayer {
			continue
		}
		*nodes = append(*nodes, redstoneNode{
			pos:    p,
			source: source,
			sink:   consumer || action,
		})
		if !relayer {
			continue
		}
		for _, neighbour := range e.appendRelayerConnectedUnseen(connBuf[:0], tx, bc, p, b, seen) {
			if nb, ok := bc.nonAir(neighbour); ok && isRedstoneRelevant(nb) {
				queue = append(queue, neighbour)
			}
		}
	}
	e.scratchQueue = queue[:0]
}

// update applies a computed input power to a consumer or action block.
func (e *redstoneEngine) update(tx *Tx, pos cube.Pos, d redstoneDirty, newPower int) {
	b := tx.Block(pos)
	oldPower, newPower := e.power[pos], ClampRedstonePower(newPower)
	if _, circuit := b.(RedstoneCircuitComponent); circuit {
		if oldPower != newPower {
			if e.circuitCauses == nil {
				e.circuitCauses = make(map[cube.Pos]redstoneDirty)
			}
			e.circuitCauses[pos] = d
			e.trackPos(pos)
		}
		e.storePower(e.power, pos, newPower)
		return
	}

	after, blockChanged := b, false
	if consumer, ok := b.(RedstonePowerConsumer); ok {
		after, blockChanged = consumer.RedstonePowerUpdate(pos, tx, newPower)
	} else if consumer, ok := b.(RedstoneEdgeConsumer); ok {
		after, blockChanged = consumer.RedstoneEdgeUpdate(pos, tx, oldPower, newPower)
	}
	action, hasAction := b.(RedstonePowerAction)
	contextAction, hasContextAction := b.(RedstonePowerContextAction)

	update := d.redstoneUpdate(pos, b, oldPower, newPower, e.currentTick)
	if blockChanged {
		update.After = after
	}
	shouldRunAction := hasContextAction || (hasAction && oldPower != newPower)
	if oldPower != newPower || blockChanged || shouldRunAction {
		if !e.redstoneUpdateAllowed(tx, update) {
			return
		}
	}

	if !blockChanged && !shouldRunAction {
		e.storePower(e.power, pos, newPower)
		return
	}

	if blockChanged {
		tx.SetBlock(pos, after, &SetOpts{DisableRedstoneUpdates: true})
		e.invalidateAroundWith(pos, d.propagatedFrom(pos), tx.Range())
		if postUpdater, ok := b.(RedstonePowerPostUpdater); ok {
			postUpdater.RedstonePowerPostUpdate(pos, tx, b, after, oldPower, newPower)
		}
	}
	if hasContextAction {
		e.storePower(e.power, pos, newPower)
		contextAction.RedstonePowerActionUpdate(pos, tx, update)
	} else if shouldRunAction {
		e.storePower(e.power, pos, newPower)
		action.RedstonePowerAction(pos, tx, oldPower, newPower)
	} else if blockChanged {
		e.storePower(e.power, pos, newPower)
	}
}

// updateGraphSources updates non-relayer source outputs before graph propagation.
func (e *redstoneEngine) updateGraphSources(tx *Tx, graph redstoneGraph, dirty map[cube.Pos]redstoneDirty) (map[cube.Pos]int, map[cube.Pos]struct{}) {
	var cancelled map[cube.Pos]int
	var checked map[cube.Pos]struct{}
	for _, node := range graph.nodes {
		if !node.source {
			continue
		}
		b, ok := tx.World().blockLoaded(node.pos)
		if !ok {
			continue
		}
		if _, ok := b.(RedstonePowerRelayer); ok {
			continue
		}
		if checked == nil {
			checked = make(map[cube.Pos]struct{})
		}
		checked[node.pos] = struct{}{}

		d := redstoneDirtyContext(dirty, node.pos)
		if !e.updateSource(tx, node.pos, d) {
			if cancelled == nil {
				cancelled = make(map[cube.Pos]int)
			}
			cancelled[node.pos] = e.output[node.pos]
		}
	}
	return cancelled, checked
}

// updateSource updates cached output power for a source and reports whether it was allowed.
func (e *redstoneEngine) updateSource(tx *Tx, pos cube.Pos, d redstoneDirty) bool {
	b := tx.Block(pos)
	oldPower, newPower := e.output[pos], e.sourcePower(pos, tx)
	if oldPower == newPower {
		return true
	}
	update := d.redstoneUpdate(pos, b, oldPower, newPower, e.currentTick)
	if !e.redstoneUpdateAllowed(tx, update) {
		return false
	}
	e.storePower(e.output, pos, newPower)
	e.invalidateAroundWith(pos, d.propagatedFrom(pos), tx.Range())
	return true
}

// storePower stores non-zero redstone power, indexes pos by chunk, and removes zero entries.
func (e *redstoneEngine) storePower(cache map[cube.Pos]int, pos cube.Pos, power int) {
	if power == 0 {
		delete(cache, pos)
		return
	}
	cache[pos] = power
	e.trackPos(pos)
}

// storeRedstonePower stores non-zero redstone power and removes zero entries from cache maps.
func storeRedstonePower(cache map[cube.Pos]int, pos cube.Pos, power int) {
	if power == 0 {
		delete(cache, pos)
		return
	}
	cache[pos] = power
}

// directPower returns the strongest direct power reaching pos from any side.
func (e *redstoneEngine) directPower(pos cube.Pos, tx *Tx) int {
	power := 0
	for _, face := range cube.Faces() {
		power = max(power, e.directPowerFrom(pos, tx, face))
	}
	return power
}

// directPowerFrom returns direct power reaching pos through face.
func (e *redstoneEngine) directPowerFrom(pos cube.Pos, tx *Tx, face cube.Face) int {
	neighbour := pos.Side(face)
	if neighbour.OutOfBounds(tx.Range()) {
		return 0
	}
	b, ok := tx.blockLoaded(neighbour)
	if !ok {
		return 0
	}
	if source, ok := b.(RedstonePowerSource); ok {
		return ClampRedstonePower(e.redstonePower(source, neighbour, tx, face.Opposite()))
	}
	return 0
}

// strongPower returns the strongest strong power reaching pos from any side.
func (e *redstoneEngine) strongPower(pos cube.Pos, tx *Tx) int {
	power := 0
	for _, face := range cube.Faces() {
		power = max(power, e.strongPowerFrom(pos, tx, face))
	}
	return power
}

// strongPowerFrom returns strong power reaching pos through face.
func (e *redstoneEngine) strongPowerFrom(pos cube.Pos, tx *Tx, face cube.Face) int {
	neighbour := pos.Side(face)
	if neighbour.OutOfBounds(tx.Range()) {
		return 0
	}
	b, ok := tx.blockLoaded(neighbour)
	if !ok {
		return 0
	}
	if source, ok := e.producerOutput(neighbour, b).(RedstoneStrongPowerSource); ok {
		if power, ok := e.suppressedSources[neighbour]; ok {
			return ClampRedstonePower(power)
		}
		return ClampRedstonePower(source.RedstoneStrongPower(neighbour, tx, face.Opposite()))
	}
	return 0
}

// conductedStrongPower returns strong power conducted through adjacent conductive blocks.
func (e *redstoneEngine) conductedStrongPower(pos cube.Pos, tx *Tx) int {
	power := 0
	for _, face := range cube.Faces() {
		power = max(power, e.conductedStrongPowerFrom(pos, tx, face))
	}
	return power
}

// conductedStrongPowerFrom returns strong power conducted through the block on face.
func (e *redstoneEngine) conductedStrongPowerFrom(pos cube.Pos, tx *Tx, face cube.Face) int {
	conductorPos := pos.Side(face)
	if conductorPos.OutOfBounds(tx.Range()) {
		return 0
	}
	conductor, ok := tx.blockLoaded(conductorPos)
	if !ok || !redstoneStrongPowerConductor(conductorPos, conductor, tx, face.Opposite()) {
		return 0
	}
	power := 0
	for _, sourceFace := range cube.Faces() {
		power = max(power, e.strongPowerFrom(conductorPos, tx, sourceFace))
	}
	return power
}

// weakBlockPower returns weak power directly applied to a conductive block by sources that weak-power blocks.
func (e *redstoneEngine) weakBlockPower(pos cube.Pos, tx *Tx) int {
	power := 0
	for _, face := range cube.Faces() {
		power = max(power, e.weakBlockPowerFrom(pos, tx, face))
	}
	return power
}

// weakBlockPowerFrom returns weak power applied to pos from face by a source that weak-powers conductive blocks.
func (e *redstoneEngine) weakBlockPowerFrom(pos cube.Pos, tx *Tx, face cube.Face) int {
	sourcePos := pos.Side(face)
	if sourcePos.OutOfBounds(tx.Range()) {
		return 0
	}
	b, ok := tx.blockLoaded(sourcePos)
	if !ok {
		return 0
	}
	if source, ok := b.(RedstonePowerSource); ok && e.redstoneWeaklyPowersBlocks(b) {
		return ClampRedstonePower(e.redstonePower(source, sourcePos, tx, face.Opposite()))
	}
	return 0
}

// conductedWeakPower returns weak power conducted through adjacent conductive blocks for mechanism activation.
func (e *redstoneEngine) conductedWeakPower(pos cube.Pos, tx *Tx) int {
	power := 0
	for _, face := range cube.Faces() {
		power = max(power, e.conductedWeakPowerFrom(pos, tx, face))
	}
	return power
}

// conductedWeakPowerFrom returns weak power conducted through the block on face for mechanism activation. It excludes
// strong power and only counts sources that explicitly weak-power conductive blocks, such as redstone dust.
func (e *redstoneEngine) conductedWeakPowerFrom(pos cube.Pos, tx *Tx, face cube.Face) int {
	conductorPos := pos.Side(face)
	if conductorPos.OutOfBounds(tx.Range()) {
		return 0
	}
	conductor, ok := tx.blockLoaded(conductorPos)
	if !ok || !redstoneStrongPowerConductor(conductorPos, conductor, tx, face.Opposite()) {
		return 0
	}
	return e.weakBlockPower(conductorPos, tx)
}

// conductedActivationPower returns power that can activate a non-relayer mechanism behind adjacent conductive blocks.
func (e *redstoneEngine) conductedActivationPower(pos cube.Pos, tx *Tx) int {
	return max(e.conductedStrongPower(pos, tx), e.conductedWeakPower(pos, tx))
}

// conductedActivationPowerFrom returns mechanism activation power conducted through the block on face.
func (e *redstoneEngine) conductedActivationPowerFrom(pos cube.Pos, tx *Tx, face cube.Face) int {
	return max(e.conductedStrongPowerFrom(pos, tx, face), e.conductedWeakPowerFrom(pos, tx, face))
}

// conductivePowerTo returns power held by pos as a conductive block, excluding direct component activation.
func (e *redstoneEngine) conductivePowerTo(pos cube.Pos, tx *Tx) int {
	b, ok := tx.blockLoaded(pos)
	if !ok || !RedstoneFullPowerConductor(pos, b, tx) {
		return 0
	}
	return max(e.strongPower(pos, tx), e.weakBlockPower(pos, tx))
}

// acceptsDirectSourcePower reports whether direct source output should activate the block at pos.
func (e *redstoneEngine) acceptsDirectSourcePower(pos cube.Pos, tx *Tx) bool {
	b, ok := tx.blockLoaded(pos)
	if !ok {
		return true
	}
	if isRedstoneRelevant(b) {
		return true
	}
	return !RedstoneFullPowerConductor(pos, b, tx)
}

// acceptsWeakConductedPower reports whether the block at pos may be activated by a weakly powered conductor.
func (e *redstoneEngine) acceptsWeakConductedPower(pos cube.Pos, tx *Tx) bool {
	b, ok := tx.blockLoaded(pos)
	if !ok {
		return true
	}
	_, relayer := b.(RedstonePowerRelayer)
	return !relayer
}

// redstoneWeaklyPowersBlocks reports whether b's weak source output can weak-power adjacent conductive blocks.
func (e *redstoneEngine) redstoneWeaklyPowersBlocks(b Block) bool {
	weakBlockPowerer, ok := b.(RedstoneWeakBlockPowerer)
	return ok && weakBlockPowerer.RedstoneWeaklyPowersBlocks()
}

// sourcePower returns the strongest output emitted by a source block.
func (e *redstoneEngine) sourcePower(pos cube.Pos, tx *Tx) int {
	b, ok := tx.blockLoaded(pos)
	if !ok {
		return 0
	}
	source, ok := b.(RedstonePowerSource)
	if !ok {
		return 0
	}
	power := 0
	for _, face := range cube.Faces() {
		power = max(power, ClampRedstonePower(e.redstonePower(source, pos, tx, face)))
	}
	return power
}

// graphPower computes propagated graph power for every graph node.
func (e *redstoneEngine) graphPower(tx *Tx, graph redstoneGraph) []int {
	n := len(graph.nodes)
	powers := e.scratchPowers[:0]
	if cap(powers) < n {
		powers = make([]int, n)
	} else {
		powers = powers[:n]
		clear(powers)
	}
	e.scratchPowers = powers
	if n == 0 {
		return powers
	}

	index := e.scratchIndex
	if index == nil {
		index = make(map[cube.Pos]int, n)
		e.scratchIndex = index
	} else {
		clear(index)
	}
	sources := growAndClearSlice(e.scratchSources, n)
	e.scratchSources = sources
	relayers := growAndClearSlice(e.scratchRelayers, n)
	e.scratchRelayers = relayers
	spans := growAndClearSlice(e.scratchEdgeSpans, n)
	e.scratchEdgeSpans = spans

	for i, node := range graph.nodes {
		index[node.pos] = i
		if b, ok := tx.World().blockLoaded(node.pos); ok {
			sources[i], _ = b.(RedstonePowerSource)
			relayers[i], _ = b.(RedstonePowerRelayer)
		}
	}
	for k := 0; k < len(graph.edges); {
		from := graph.edges[k].from
		end := k + 1
		for end < len(graph.edges) && graph.edges[end].from == from {
			end++
		}
		spans[from] = redstoneEdgeSpan{start: k, end: end}
		k = end
	}

	queue := e.scratchGraphQueue[:0]
	push := func(i, power int) {
		power = ClampRedstonePower(power)
		if power <= powers[i] {
			return
		}
		powers[i] = power
		queue = append(queue, i)
	}

	for i, node := range graph.nodes {
		if node.sink && relayers[i] == nil {
			push(i, e.conductedActivationPower(node.pos, tx))
			continue
		}
		push(i, e.conductedStrongPower(node.pos, tx))
	}

	for i, source := range sources {
		if source == nil || relayers[i] != nil {
			continue
		}
		pos := graph.nodes[i].pos
		for _, face := range cube.Faces() {
			j, ok := index[pos.Side(face)]
			if !ok {
				continue
			}
			push(j, ClampRedstonePower(e.redstonePower(source, pos, tx, face)))
		}
	}

	for head := 0; head < len(queue); head++ {
		i := queue[head]
		if relayers[i] == nil {
			continue
		}
		sp := spans[i]
		for _, edge := range graph.edges[sp.start:sp.end] {
			push(edge.to, powers[i]-edge.weight)
		}
	}
	e.scratchGraphQueue = queue[:0]
	clear(sources)
	clear(relayers)
	clear(index)
	return powers
}

func growAndClearSlice[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	clear(s)
	return s
}

// powerTo returns the strongest redstone power currently reaching pos.
func (e *redstoneEngine) powerTo(pos cube.Pos, tx *Tx) int {
	if power, cached := e.circuitInputs[pos]; cached {
		return power
	}
	power := 0
	for _, face := range cube.Faces() {
		power = max(power, e.powerFrom(pos, tx, face))
	}
	if e.acceptsWeakConductedPower(pos, tx) {
		power = max(power, e.conductedActivationPower(pos, tx))
	} else {
		power = max(power, e.conductedStrongPower(pos, tx))
	}
	return ClampRedstonePower(power)
}

// powerFrom returns redstone power reaching pos through face.
func (e *redstoneEngine) powerFrom(pos cube.Pos, tx *Tx, face cube.Face) int {
	power := e.conductedStrongPowerFrom(pos, tx, face)
	if e.acceptsWeakConductedPower(pos, tx) {
		power = e.conductedActivationPowerFrom(pos, tx, face)
	}
	type step struct {
		pos   cube.Pos
		from  cube.Face
		loss  int
		depth int
	}
	type seenEntry struct {
		pos  cube.Pos
		loss int
	}
	var queueBuf [32]step
	queue := append(queueBuf[:0], step{pos: pos.Side(face), from: face.Opposite(), loss: 0, depth: 0})
	var seenBuf [32]seenEntry
	seenList := seenBuf[:0]
	var seenMap map[cube.Pos]int
	var nbrBuf [26]cube.Pos
	for head := 0; head < len(queue); head++ {
		s := queue[head]
		if s.pos.OutOfBounds(tx.Range()) || s.loss >= 15 || s.depth >= 15 || s.pos == pos {
			continue
		}
		if seenMap != nil {
			if loss, ok := seenMap[s.pos]; ok && loss <= s.loss {
				continue
			}
			seenMap[s.pos] = s.loss
		} else {
			found := -1
			for idx := range seenList {
				if seenList[idx].pos == s.pos {
					found = idx
					break
				}
			}
			switch {
			case found >= 0:
				if seenList[found].loss <= s.loss {
					continue
				}
				seenList[found].loss = s.loss
			case len(seenList) < len(seenBuf):
				seenList = append(seenList, seenEntry{pos: s.pos, loss: s.loss})
			default:
				seenMap = make(map[cube.Pos]int, 64)
				for _, entry := range seenList {
					seenMap[entry.pos] = entry.loss
				}
				seenMap[s.pos] = s.loss
			}
		}

		b, ok := tx.blockLoaded(s.pos)
		if !ok {
			continue
		}
		relayer, isRelayer := b.(RedstonePowerRelayer)
		// See graphPower: relayers carry recomputed power through edges, so their
		// stored RedstonePower should not count as an independent source here.
		if source, ok := b.(RedstonePowerSource); ok && !isRelayer && e.acceptsDirectSourcePower(pos, tx) {
			power = max(power, ClampRedstonePower(e.redstonePower(source, s.pos, tx, s.from)-s.loss))
		}
		if !isRelayer {
			continue
		}
		for _, next := range e.appendRelayerNeighbourPositions(nbrBuf[:0], tx, s.pos, b) {
			to := redstoneStepFace(s.pos, next)
			if to == s.from {
				continue
			}
			nextBlock, ok := tx.blockLoaded(next)
			if !ok {
				continue
			}
			loss := s.loss
			if _, nextRelayer := nextBlock.(RedstonePowerRelayer); nextRelayer {
				loss += max(relayer.RedstoneSignalLoss(s.pos, tx), 1)
			}
			if loss <= 15 {
				queue = append(queue, step{pos: next, from: to.Opposite(), loss: loss, depth: s.depth + 1})
			}
		}
	}
	return ClampRedstonePower(power)
}

// redstonePower reads source power while guarding against recursive source evaluation.
func (e *redstoneEngine) redstonePower(source RedstonePowerSource, pos cube.Pos, tx *Tx, face cube.Face) int {
	if producer, ok := source.(RedstoneCircuitProducer); ok {
		if next, ok := e.producerBlock(pos, producer).(RedstonePowerSource); ok {
			source = next
		} else {
			return 0
		}
	}
	if e.readingCircuitOutputs {
		if pending, ok := e.circuitOutputs[pos].(RedstonePowerSource); ok {
			source = pending
		}
	}
	if power, ok := e.suppressedSources[pos]; ok {
		return ClampRedstonePower(power)
	}
	if _, ok := e.evaluating[pos]; ok {
		return 0
	}
	e.evaluating[pos] = struct{}{}
	defer delete(e.evaluating, pos)
	return source.RedstonePower(pos, tx, face)
}

// redstoneUpdateAllowed dispatches redstone callbacks and reports whether the update was cancelled.
func (e *redstoneEngine) redstoneUpdateAllowed(tx *Tx, update RedstoneUpdate) bool {
	ctx := tx.Event()
	tx.World().Handler().HandleRedstoneUpdate(ctx, update)
	return !ctx.Cancelled()
}

// redstoneStrongPowerConductor reports whether b can conduct strong power through face.
func redstoneStrongPowerConductor(pos cube.Pos, b Block, tx *Tx, face cube.Face) bool {
	if !b.Model().FaceSolid(pos, face, tx) {
		return false
	}
	if _, ok := b.(RedstoneNonConductive); ok {
		return false
	}
	if diffuser, ok := b.(lightDiffuser); ok && diffuser.LightDiffusionLevel() == 0 {
		return false
	}
	return true
}

// RedstoneFullPowerConductor reports whether b is a full solid redstone conductor according to the default redstone
// conductivity rules.
func RedstoneFullPowerConductor(pos cube.Pos, b Block, tx *Tx) bool {
	if _, ok := b.(RedstoneNonConductive); ok {
		return false
	}
	if diffuser, ok := b.(lightDiffuser); ok && diffuser.LightDiffusionLevel() == 0 {
		return false
	}
	m := b.Model()
	for _, face := range redstoneSortedFaces {
		if !m.FaceSolid(pos, face, tx) {
			return false
		}
	}
	return true
}

// compileEdges builds deterministic weighted edges between relayer-connected nodes.
func (e *redstoneEngine) compileEdges(tx *Tx, bc *redstoneBlockCache, nodes []redstoneNode) []redstoneEdge {
	index := e.scratchIndex
	if index == nil {
		index = make(map[cube.Pos]int, len(nodes))
		e.scratchIndex = index
	} else {
		clear(index)
	}
	for i, node := range nodes {
		index[node.pos] = i
	}
	edges := e.scratchEdges[:0]
	var nbrBuf [26]cube.Pos
	for i, node := range nodes {
		b, loaded := bc.nonAir(node.pos)
		if !loaded {
			continue
		}
		relayer, ok := b.(RedstonePowerRelayer)
		if !ok {
			continue
		}
		for _, neighbour := range e.appendRelayerNeighbourPositionsUnsorted(nbrBuf[:0], tx, node.pos, b) {
			j, ok := index[neighbour]
			if !ok {
				continue
			}
			weight := 0
			if neighbourBlock, ok := bc.nonAir(neighbour); ok {
				if _, neighbourRelayer := neighbourBlock.(RedstonePowerRelayer); neighbourRelayer {
					weight = max(relayer.RedstoneSignalLoss(node.pos, tx), 1)
				}
			}
			edges = append(edges, redstoneEdge{from: i, to: j, weight: weight})
		}
	}
	clear(index)
	slices.SortFunc(edges, compareRedstoneEdge)
	e.scratchEdges = edges
	return edges
}

func (e *redstoneEngine) redstoneRelayerNeighbourPositions(tx *Tx, pos cube.Pos, b Block) []cube.Pos {
	return e.appendRelayerNeighbourPositions(nil, tx, pos, b)
}

// appendRelayerNeighbourPositions appends sorted relayer neighbours for b at pos into dst.
func (e *redstoneEngine) appendRelayerNeighbourPositions(dst []cube.Pos, tx *Tx, pos cube.Pos, b Block) []cube.Pos {
	if neighbourer, ok := b.(RedstonePowerRelayerNeighbourer); ok {
		dst = append(dst, neighbourer.RedstoneRelayerNeighbours(pos, tx)...)
		slices.SortFunc(dst, compareBlockPos)
		return dst
	}
	ra := tx.Range()
	for _, face := range redstoneSortedFaces {
		neighbour := pos.Side(face)
		if !neighbour.OutOfBounds(ra) {
			dst = append(dst, neighbour)
		}
	}
	return dst
}

// appendRelayerNeighbourPositionsUnsorted appends relayer neighbours for b at pos into dst without sorting.
func (e *redstoneEngine) appendRelayerNeighbourPositionsUnsorted(dst []cube.Pos, tx *Tx, pos cube.Pos, b Block) []cube.Pos {
	if neighbourer, ok := b.(RedstonePowerRelayerNeighbourer); ok {
		return append(dst, neighbourer.RedstoneRelayerNeighbours(pos, tx)...)
	}
	ra := tx.Range()
	for _, face := range redstoneSortedFaces {
		neighbour := pos.Side(face)
		if !neighbour.OutOfBounds(ra) {
			dst = append(dst, neighbour)
		}
	}
	return dst
}

// appendRelayerConnectedUnseen appends unseen relayer neighbours connected to pos in either direction.
// Callers sort the final compiled node set, so intermediate ordering is not required.
func (e *redstoneEngine) appendRelayerConnectedUnseen(dst []cube.Pos, tx *Tx, bc *redstoneBlockCache, pos cube.Pos, b Block, seen map[cube.Pos]struct{}) []cube.Pos {
	var outBuf [26]cube.Pos
	outgoing := e.appendRelayerNeighbourPositionsUnsorted(outBuf[:0], tx, pos, b)
	for _, n := range outgoing {
		if _, visited := seen[n]; !visited {
			dst = append(dst, n)
		}
	}
	initialLen := len(dst)
	ra := bc.ra
	var revBuf [26]cube.Pos
	minY, maxY := max(pos[1]-1, ra[0]), min(pos[1]+1, ra[1])
	for x := pos[0] - 1; x <= pos[0]+1; x++ {
		for y := minY; y <= maxY; y++ {
			for z := pos[2] - 1; z <= pos[2]+1; z++ {
				candidate := cube.Pos{x, y, z}
				if candidate == pos {
					continue
				}
				if _, visited := seen[candidate]; visited {
					continue
				}
				if slices.Contains(dst[:initialLen], candidate) {
					continue
				}
				candidateBlock, ok := bc.nonAir(candidate)
				if !ok {
					continue
				}
				if _, ok := candidateBlock.(RedstonePowerRelayer); !ok {
					continue
				}
				if slices.Contains(e.appendRelayerNeighbourPositionsUnsorted(revBuf[:0], tx, candidate, candidateBlock), pos) {
					dst = append(dst, candidate)
				}
			}
		}
	}
	return dst
}

// redstoneStepFace returns the dominant face direction from one relayer position to another.
func redstoneStepFace(from, to cube.Pos) cube.Face {
	dx, dy, dz := to[0]-from[0], to[1]-from[1], to[2]-from[2]
	switch {
	case dy > 0:
		return cube.FaceUp
	case dy < 0:
		return cube.FaceDown
	case dx > 0:
		return cube.FaceEast
	case dx < 0:
		return cube.FaceWest
	case dz > 0:
		return cube.FaceSouth
	case dz < 0:
		return cube.FaceNorth
	default:
		return cube.FaceUp
	}
}

// classifyRedstoneBlock reports the redstone capabilities implemented by b.
func classifyRedstoneBlock(b Block) (source, consumer, action, relayer bool) {
	_, source = b.(RedstonePowerSource)
	_, consumer = b.(RedstonePowerConsumer)
	if !consumer {
		_, consumer = b.(RedstoneEdgeConsumer)
	}
	_, action = b.(RedstonePowerAction)
	if !action {
		_, action = b.(RedstonePowerContextAction)
	}
	_, relayer = b.(RedstonePowerRelayer)
	return
}

// isRedstoneRelevant reports whether b should be included in redstone graph compilation.
func isRedstoneRelevant(b Block) bool {
	source, consumer, action, relayer := classifyRedstoneBlock(b)
	if source || consumer || action || relayer {
		return true
	}
	if _, ok := b.(RedstoneStrongPowerSource); ok {
		return true
	}
	_, producer := b.(RedstoneCircuitProducer)
	return producer
}

// compareBlockPos orders positions deterministically by Y, Z, then X.
func compareBlockPos(a, b cube.Pos) int {
	if a[1] != b[1] {
		return a[1] - b[1]
	}
	if a[2] != b[2] {
		return a[2] - b[2]
	}
	return a[0] - b[0]
}

// compareRedstoneEdge orders edges deterministically by endpoints and weight.
func compareRedstoneEdge(a, b redstoneEdge) int {
	if a.from != b.from {
		return a.from - b.from
	}
	if a.to != b.to {
		return a.to - b.to
	}
	return a.weight - b.weight
}

// ClampRedstonePower clamps power to the vanilla 0-15 redstone range.
func ClampRedstonePower(power int) int {
	if power < 0 {
		return 0
	}
	if power > 15 {
		return 15
	}
	return power
}
