package world

import (
	"slices"

	"github.com/dm-vev/adamant/server/block/cube"
)

// redstoneGraph is the immediate-power network compiled for one engine tick. Edges are signal loss between relayers
// only — never delay, direction locking, or mechanical state — so delayed or directional components stay as graph
// endpoints and drive their own state changes via scheduled ticks or actions.
type redstoneGraph struct {
	nodes []redstoneNode
	edges []redstoneEdge
	index map[cube.Pos]int
}

// redstoneNode represents one redstone-relevant block in a compiled graph.
type redstoneNode struct {
	pos           cube.Pos
	source        bool
	sink          bool
	sourceChecked bool
}

// redstoneEdge connects two graph nodes with a signal-loss weight.
type redstoneEdge struct {
	from, to int
	weight   int
}

type redstoneEdgeSpan struct {
	start, end int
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
// Its nodes, edges and position index are valid until the next compilation
// or the end of the tick, whichever comes first.
func (e *redstoneEngine) compile(tx *Tx, candidates []cube.Pos) redstoneGraph {
	bc := newRedstoneBlockCache(tx)
	nodes := e.scratchNodes[:0]
	// A circuit input pass can already have compiled a graph this tick.
	seen := resetRedstoneMap(e.scratchSeen)
	if seen == nil {
		seen = make(map[cube.Pos]struct{}, min(len(candidates)*2, maxRedstoneScratch))
		e.scratchSeen = seen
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
	slices.SortFunc(nodes, func(a, b redstoneNode) int {
		return compareBlockPos(a.pos, b.pos)
	})
	e.scratchNodes = nodes

	index := resetRedstoneMap(e.scratchIndex)
	if index == nil {
		index = make(map[cube.Pos]int, len(nodes))
		e.scratchIndex = index
	}
	for i, node := range nodes {
		index[node.pos] = i
	}
	edges := e.compileEdges(tx, &bc, nodes, index)
	return redstoneGraph{nodes: nodes, edges: edges, index: index}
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

// compileEdges builds deterministic weighted edges between relayer-connected nodes.
func (e *redstoneEngine) compileEdges(tx *Tx, bc *redstoneBlockCache, nodes []redstoneNode, index map[cube.Pos]int) []redstoneEdge {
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
	slices.SortFunc(edges, compareRedstoneEdge)
	e.scratchEdges = edges
	return edges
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

	sources := growAndClearSlice(e.scratchSources, n)
	e.scratchSources = sources
	defer clear(sources)
	relayers := growAndClearSlice(e.scratchRelayers, n)
	e.scratchRelayers = relayers
	defer clear(relayers)
	spans := growAndClearSlice(e.scratchEdgeSpans, n)
	e.scratchEdgeSpans = spans

	for i, node := range graph.nodes {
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
			j, ok := graph.index[pos.Side(face)]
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
	_, custom := b.(RedstonePowerRelayerNeighbourer)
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
				// Ordinary relayers already covered every in-range face.
				// Custom relayers can also have diagonal or one-way connections.
				if !custom && redstoneManhattanDistance(candidate, pos) == 1 {
					continue
				}
				if _, visited := seen[candidate]; visited {
					continue
				}
				if custom && slices.Contains(outgoing, candidate) {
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
