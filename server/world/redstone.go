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
// Bedrock circuit components. Stateful capacitors cache inputs and advance on
// a shared clock. Other consumers use neighbour updates and scheduled ticks.
type redstoneEngine struct {
	currentTick           int64
	dirty                 map[cube.Pos]redstoneDirty
	dirtyScratch          map[cube.Pos]redstoneDirty
	dirtyByChanged        map[ChunkPos]map[cube.Pos]struct{}
	spareDirtySets        []map[cube.Pos]struct{}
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

// maxRedstoneScratch limits retained entries per buffer, not the number of
// positions or edges that a tick can process.
const maxRedstoneScratch = 4096

func resetRedstoneMap[K comparable, V any](m map[K]V) map[K]V {
	// Check before clearing. Go maps keep their backing storage on clear.
	if len(m) > maxRedstoneScratch {
		return nil
	}
	clear(m)
	return m
}

func resetRedstoneSlice[T any](s []T) []T {
	if cap(s) > maxRedstoneScratch {
		return nil
	}
	return s[:0]
}

// releaseScratch runs after both circuit and immediate-power evaluation,
// including early returns and panics. graphPower clears block references
// before returning so a smaller second graph cannot leave a live tail.
func (e *redstoneEngine) releaseScratch() {
	e.scratchSeen = resetRedstoneMap(e.scratchSeen)
	e.scratchIndex = resetRedstoneMap(e.scratchIndex)
	e.scratchGroupCached = resetRedstoneMap(e.scratchGroupCached)
	e.scratchCandidates = resetRedstoneSlice(e.scratchCandidates)
	e.scratchDirtyList = resetRedstoneSlice(e.scratchDirtyList)
	e.scratchNodes = resetRedstoneSlice(e.scratchNodes)
	e.scratchQueue = resetRedstoneSlice(e.scratchQueue)
	e.scratchEdges = resetRedstoneSlice(e.scratchEdges)
	e.scratchPowers = resetRedstoneSlice(e.scratchPowers)
	e.scratchSources = resetRedstoneSlice(e.scratchSources)
	e.scratchRelayers = resetRedstoneSlice(e.scratchRelayers)
	e.scratchEdgeSpans = resetRedstoneSlice(e.scratchEdgeSpans)
	e.scratchGraphQueue = resetRedstoneSlice(e.scratchGraphQueue)
	e.scratchRelayersPos = resetRedstoneSlice(e.scratchRelayersPos)
	e.scratchOutPositions = resetRedstoneSlice(e.scratchOutPositions)
}

// tick evaluates all dirty redstone positions for the current world tick.
func (e *redstoneEngine) tick(tx *Tx, tick int64) {
	if e == nil {
		return
	}
	defer e.releaseScratch()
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
	dirtyList := e.scratchDirtyList[:0]
	for pos, d := range dirty {
		dirtyList = append(dirtyList, redstoneDirtyEntry{pos: pos, d: d})
	}
	e.scratchDirtyList = dirtyList

	previousSuppressed := e.suppressedSources
	e.suppressedSources = e.updateGraphSources(tx, graph, dirty, dirtyList)
	defer func() {
		e.suppressedSources = previousSuppressed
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
		if !node.source || node.sourceChecked {
			continue
		}
		d := redstoneDirtyContextSlice(dirty, dirtyList, node.pos)
		e.updateSource(tx, node.pos, d)
	}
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
func (e *redstoneEngine) updateGraphSources(tx *Tx, graph redstoneGraph, dirty map[cube.Pos]redstoneDirty, dirtyList []redstoneDirtyEntry) map[cube.Pos]int {
	var cancelled map[cube.Pos]int
	for i, node := range graph.nodes {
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
		// Even cancelled sources must be skipped in the post-propagation pass.
		graph.nodes[i].sourceChecked = true
		d := redstoneDirtyContextSlice(dirty, dirtyList, node.pos)
		if !e.updateSource(tx, node.pos, d) {
			if cancelled == nil {
				cancelled = make(map[cube.Pos]int)
			}
			cancelled[node.pos] = e.output[node.pos]
		}
	}
	return cancelled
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

// redstoneUpdateAllowed dispatches redstone callbacks and reports whether the update was cancelled.
func (e *redstoneEngine) redstoneUpdateAllowed(tx *Tx, update RedstoneUpdate) bool {
	ctx := tx.Event()
	tx.World().Handler().HandleRedstoneUpdate(ctx, update)
	return !ctx.Cancelled()
}
