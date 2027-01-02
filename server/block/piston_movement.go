package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
)

func (p Piston) doMove(pos cube.Pos, tx *world.Tx, extending bool) bool {
	calc := newPistonMoveCalculator(pos, p, tx, extending)
	canMove := calc.canMove()
	if !canMove && extending {
		return false
	}

	attached := make([]cube.Pos, 0)
	if canMove && (p.Sticky || extending) {
		destroySet := make(map[cube.Pos]struct{}, len(calc.toDestroy))
		for _, destroyPos := range calc.toDestroy {
			destroySet[destroyPos] = struct{}{}
		}
		for i := len(calc.toDestroy) - 1; i >= 0; i-- {
			destroyPos := calc.toDestroy[i]
			bl := tx.Block(destroyPos)
			if _, air := bl.(Air); air {
				continue
			}
			breakBlock(bl, destroyPos, tx)
			removeDependents(destroyPos, tx, destroySet)
		}
		attached = append(attached, calc.toMove...)
		moveDir := p.Facing
		if !extending {
			moveDir = moveDir.Opposite()
		}
		sortPistonBlocks(attached, moveDir)
		if !p.spawnMovingBlocks(pos, attached, moveDir, extending, tx) {
			return false
		}
	}

	if _, ok := tx.Block(pos).(Piston); !ok {
		return false
	}
	if extending {
		tx.SetBlock(pos.Side(p.Facing), PistonHead{Facing: p.Facing, Sticky: p.Sticky}, nil)
	} else {
		headPos := pos.Side(p.Facing)
		if moving, ok := tx.Block(headPos).(MovingBlock); !ok || moving.PistonPos != pos {
			tx.SetBlock(headPos, Air{}, nil)
		}
	}

	p.startMove(extending, attached)
	p.moveCollidedEntities(pos, tx)
	if _, ok := tx.Block(pos).(Piston); !ok {
		return false
	}
	p.store(pos, tx)
	p.emitPistonAction(pos, tx, extending, false)
	return true
}

func (p Piston) emitPistonAction(pos cube.Pos, tx *world.Tx, extending, finished bool) {
	viewers := tx.Viewers(pos.Vec3())
	action := PistonAction{
		Facing:    p.Facing,
		Sticky:    p.Sticky,
		Extending: extending,
		Finished:  finished,
	}
	for _, v := range viewers {
		v.ViewBlockAction(pos, action)
	}
	tx.ReleaseViewers(viewers)
}

func (p *Piston) startMove(extending bool, blocks []cube.Pos) {
	p.hasRequest = false
	p.Moving = true
	p.Extending = extending
	p.Attached = append(p.Attached[:0], blocks...)
	if extending {
		p.State = pistonStateExtending
		p.NewState = pistonStateExtending
		p.Progress, p.LastProgress = 0, 0
		return
	}
	p.State = pistonStateRetracting
	p.NewState = pistonStateRetracting
	p.Progress, p.LastProgress = 1, 1
}

func (p *Piston) finishMove(pos cube.Pos, tx *world.Tx) {
	pushDir := p.Facing
	if p.Extending {
		p.State = pistonStateExtended
		p.NewState = pistonStateExtended
	} else {
		p.State = pistonStateRetracted
		p.NewState = pistonStateRetracted
		p.Extending = false
		pushDir = p.Facing.Opposite()
	}

	p.restoreMovingBlocks(pos, pushDir, tx)

	if !p.Extending {
		headPos := pos.Side(p.Facing)
		if _, ok := tx.Block(headPos).(PistonHead); ok {
			tx.SetBlock(headPos, nil, nil)
		}
	}

	p.Moving = false
	p.Attached = nil
	p.store(pos, tx)
	p.emitPistonAction(pos, tx, p.Extending, true)
}

func (p Piston) restoreMovingBlocks(pistonPos cube.Pos, direction cube.Face, tx *world.Tx) {
	attached := append([]cube.Pos(nil), p.Attached...)
	sortPistonBlocks(attached, direction)
	for _, basePos := range attached {
		movingPos := basePos.Side(direction)
		if b, loaded := tx.BlockLoaded(movingPos); loaded {
			if mb, ok := b.(MovingBlock); ok && mb.PistonPos == pistonPos {
				mb.restore(movingPos, tx)
			}
		}
	}
}

func (p Piston) spawnMovingBlocks(pistonPos cube.Pos, blocks []cube.Pos, dir cube.Face, extending bool, tx *world.Tx) bool {
	// Remember the original destination cells before sources are cleared. BDS
	// retains a second actor notification for a destination that was occupied.
	occupied := make([]bool, len(blocks))
	for i, from := range blocks {
		b, loaded := tx.BlockLoaded(from.Side(dir))
		if !loaded {
			return false
		}
		_, air := b.(Air)
		occupied[i] = !air
	}
	for i, from := range blocks {
		to := from.Side(dir)
		if _, loaded := tx.BlockLoaded(from); !loaded {
			continue
		}
		if _, loaded := tx.BlockLoaded(to); !loaded {
			continue
		}
		b := tx.Block(from)
		if from == pistonPos || to == pistonPos || isPistonImmovable(b) {
			continue
		}
		var oldPairInv *inventory.Inventory
		if cb, ok := b.(chestBlock); ok {
			oldPairInv = cb.chestData().pairInv
		}
		b = prepareMovedContainer(from, b, tx)
		movingEntity := encodeNestedBlockEntity(from, b)
		detachAndClearMovedContainer(from, b, oldPairInv, tx)
		mb := MovingBlock{Moving: b, MovingEntity: movingEntity, PistonPos: pistonPos, Expanding: extending, repeatUpdate: occupied[i]}
		tx.SetBlock(to, mb, nil)
		// Native _spawnMovingBlock invokes the new moving actor's contact
		// callback before returning, separately from the following actor step.
		motion := p
		motion.startMove(extending, blocks)
		motion.moveMovingBlockEntities(mb, to, dir, tx)
		tx.SetBlock(from, nil, nil)
	}
	return true
}

// Native _spawnMovingBlocks stably sorts AttachedBlocks by their projection on
// the movement direction before spawning. The twelve-block limit selects its
// insertion-sort path. Compare coordinate differences as native signed int32.
func sortPistonBlocks(blocks []cube.Pos, direction cube.Face) {
	delta := (cube.Pos{}).Side(direction)
	before := func(a, b cube.Pos) bool {
		var dot float32
		for axis := range 3 {
			dot += float32(int32(a[axis])-int32(b[axis])) * float32(delta[axis])
		}
		return dot > 0
	}
	for i := 1; i < len(blocks); i++ {
		value, j := blocks[i], i
		for j > 0 && before(value, blocks[j-1]) {
			blocks[j] = blocks[j-1]
			j--
		}
		blocks[j] = value
	}
}

func isEmptyOrReplaceable(tx *world.Tx, pos cube.Pos) bool {
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	if _, ok := b.(Air); ok {
		return true
	}
	if r, ok := b.(Replaceable); ok {
		return r.ReplaceableBy(Air{})
	}
	return false
}

func canPushBlock(pos cube.Pos, b world.Block, face cube.Face, destroyBlocks, extending bool, tx *world.Tx, pistonPos cube.Pos) bool {
	if pos.Y() < tx.Range()[0] || pos.Y() > tx.Range()[1] {
		return false
	}
	if face == cube.FaceDown && pos.Y() == tx.Range()[0] {
		return false
	}
	if face == cube.FaceUp && pos.Y() == tx.Range()[1] {
		return false
	}
	if pos == pistonPos {
		return false
	}
	if isEmptyOrReplaceable(tx, pos) {
		return true
	}
	if isPistonImmovable(b) {
		return false
	}
	if breaksWhenMoved(b) {
		return destroyBlocks || sticksToPiston(b)
	}
	return true
}

func breaksWhenMoved(b world.Block) bool {
	name, _ := b.EncodeBlock()
	return nativePistonMovement(name) == pistonPopped
}

func sticksToPiston(b world.Block) bool {
	name, _ := b.EncodeBlock()
	return nativePistonSticky(name)
}

func isPistonImmovable(b world.Block) bool {
	if piston, ok := b.(Piston); ok && piston.State != pistonStateRetracted {
		// The native walker also checks the actor's movable flag. A piston
		// has PushPull component data but is movable only while retracted.
		return true
	}
	name, _ := b.EncodeBlock()
	return nativePistonMovement(name) == pistonImmovable
}

type pistonMoveCalculator struct {
	pistonPos      cube.Pos
	armPos         cube.Pos
	blockToMove    cube.Pos
	hasBlockToMove bool
	moveDirection  cube.Face
	extending      bool
	sticky         bool
	tx             *world.Tx
	toMove         []cube.Pos
	toDestroy      []cube.Pos
}

func newPistonMoveCalculator(pos cube.Pos, piston Piston, tx *world.Tx, extending bool) pistonMoveCalculator {
	calc := pistonMoveCalculator{
		pistonPos: pos,
		extending: extending,
		sticky:    piston.Sticky,
		tx:        tx,
		toMove:    make([]cube.Pos, 0, pistonMoveLimit),
		toDestroy: make([]cube.Pos, 0, 1),
	}
	face := piston.Facing
	if extending {
		calc.moveDirection = face
		calc.blockToMove = pos.Side(face)
		calc.hasBlockToMove = true
		return calc
	}
	calc.armPos = pos.Side(face)
	calc.moveDirection = face.Opposite()
	if piston.Sticky {
		calc.blockToMove = stepPos(pos, face, 2)
		calc.hasBlockToMove = true
	}
	return calc
}

func (c *pistonMoveCalculator) canMove() bool {
	if !c.sticky && !c.extending {
		return true
	}
	c.toMove = c.toMove[:0]
	c.toDestroy = c.toDestroy[:0]
	if !c.hasBlockToMove {
		return true
	}

	return c.walk(c.blockToMove, c.moveDirection)
}

// walk follows native _attachedBlockWalker's depth-first discovery. Adhesive
// branches explore every face except their incoming edge; ordinary payloads
// continue along movement. A lateral immovable neighbour does not prevent a
// move, whereas an obstruction along the movement direction does.
func (c *pistonMoveCalculator) walk(pos cube.Pos, incoming cube.Face) bool {
	if containsPos(c.toMove, pos) || (!c.extending && pos == c.armPos) {
		return true
	}
	if isEmptyOrReplaceable(c.tx, pos) {
		return true
	}
	b, loaded := c.tx.BlockLoaded(pos)
	if !loaded {
		return incoming != c.moveDirection
	}
	name, _ := b.EncodeBlock()
	movement := nativePistonMovement(name)
	if !c.extending && pos == c.blockToMove && (movement == pistonPush || movement == pistonPopped) {
		// Neither Push-only nor Popped is pulled by the sticky head. Native's
		// initial incoming edge differs from the retraction's movement edge.
		return true
	}
	if movement == pistonPush && incoming != c.moveDirection {
		// Native Push accepts a forced forward push, without side adhesion.
		return true
	}
	if pos == c.pistonPos || !canPushBlock(pos, b, c.moveDirection, true, c.extending, c.tx, c.pistonPos) {
		return incoming != c.moveDirection
	}
	if breaksWhenMoved(b) {
		if incoming == c.moveDirection {
			c.toDestroy = append(c.toDestroy, pos)
		}
		return true
	}
	c.toMove = append(c.toMove, pos)
	if len(c.toMove) > pistonMoveLimit {
		return false
	}
	if !sticksToPiston(b) {
		return c.walk(pos.Side(c.moveDirection), c.moveDirection)
	}
	// The native neighbour table uses piston-facing directions; horizontal
	// indices convert to South/North/East/West in physical block coordinates.
	for _, face := range [...]cube.Face{cube.FaceUp, cube.FaceDown, cube.FaceSouth, cube.FaceNorth, cube.FaceEast, cube.FaceWest} {
		if face == incoming.Opposite() {
			continue
		}
		next := pos.Side(face)
		other, loaded := c.tx.BlockLoaded(next)
		if !loaded {
			if face != c.moveDirection {
				continue
			}
			return false
		}
		if face != c.moveDirection && sticksToPiston(other) {
			id, _ := b.EncodeBlock()
			otherID, _ := other.EncodeBlock()
			if id != otherID {
				continue
			}
		}
		if !c.walk(next, face) {
			return false
		}
	}
	return true
}

func stepPos(pos cube.Pos, face cube.Face, count int) cube.Pos {
	for i := 0; i < count; i++ {
		pos = pos.Side(face)
	}
	return pos
}

func containsPos(positions []cube.Pos, pos cube.Pos) bool {
	return indexPos(positions, pos) != -1
}

func indexPos(positions []cube.Pos, pos cube.Pos) int {
	for i, current := range positions {
		if current == pos {
			return i
		}
	}
	return -1
}
