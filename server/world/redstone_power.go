package world

import "github.com/dm-vev/adamant/server/block/cube"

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
