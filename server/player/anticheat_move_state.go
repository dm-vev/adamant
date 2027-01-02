package player

import (
	"math"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// lastMove is what the movement checks keep of the move the client made
// before: its parts, the vertical part of the one before it, and the state
// of the player before it.
type lastMove struct {
	horizontal, vertical float64
	prevVertical         float64
	ground, liquid       bool
	friction             float64
	// lenient is State.Lenient before the move, and claim is set if the
	// client said it collided below in the move, and rose no more than it
	// steps.
	lenient, claim bool
}

// moveState returns the state the envelopes of a move of delta are made of:
// what the server knows of the player before the move, and of the move
// before it.
func (p *Player) moveState(ac *acState, delta mgl64.Vec3) anticheat.State {
	pos := p.Position()
	ground := p.clientGround(ac)
	reg := p.tx.World().BlockRegistry()
	feetPos := cube.PosFromVec3(pos)
	feetRID, feetLoaded := p.tx.BlockRID(feetPos)
	belowPos := cube.PosFromVec3(pos.Sub(mgl64.Vec3{0, 0.5000001, 0}))
	belowRID, belowLoaded := p.tx.BlockRID(belowPos)
	latency := p.latencyTicks(ac)
	return anticheat.State{
		Lenient:        ground && !p.onGround,
		PrevLenient:    ac.last.lenient,
		Speed:          p.heldSpeedWithLatency(ac, latency),
		MaySprint:      !p.sprinting && !p.crawling && (p.hunger.canSprint() || !p.GameMode().AllowsTakingDamage()),
		Ground:         ground,
		Friction:       frictionAtRID(belowRID, belowLoaded, reg),
		Liquid:         p.inLiquid(),
		Rises:          delta[1] > 1e-6,
		PrevHorizontal: ac.last.horizontal,
		PrevGround:     ac.last.ground,
		PrevFriction:   ac.last.friction,
		PrevLiquid:     ac.last.liquid,
		PrevVertical:   ac.last.vertical,
		Climbing:       p.climbingAt(feetPos, feetRID, feetLoaded, reg),
		Bubbles:        p.upwardBubblesAt(feetPos, feetRID, feetLoaded, belowPos, belowRID, belowLoaded, reg),
		JumpBoost:      p.heldEffectWithLatency(ac, &ac.jumpBoost, effect.JumpBoost, latency),
		Levitation:     p.heldEffectWithLatency(ac, &ac.levitation, effect.Levitation, latency),
		JumpFactor:     jumpFactorAtRID(feetRID, feetLoaded, belowRID, belowLoaded, reg),
		SlowFalling:    p.hasEffect(effect.SlowFalling),
		Bounce:         p.bounceAt(ac, belowRID, belowLoaded, ground, reg),
		Step:           ac.conf.Ascend.StepHeight,
		Impulse:        p.pendingImpulse(ac),
	}
}

// hasEffect reports whether the player has an effect of the type passed.
func (p *Player) hasEffect(t effect.Type) bool {
	_, ok := p.Effect(t)
	return ok
}

// climbingAt reports whether a player at feetPos climbs: on a ladder, a vine or
// another climbable block, in scaffolding, or in powder snow in leather boots.
func (p *Player) climbingAt(feetPos cube.Pos, rid uint32, loaded bool, reg world.BlockRegistry) bool {
	if !loaded {
		return false
	}
	flags := reg.BlockFlags(rid)
	if flags.IsPowderSnow() {
		boots, ok := p.Armour().Boots().Item().(item.Boots)
		_, leather := boots.Tier.(item.ArmourTierLeather)
		return ok && leather
	}
	if flags.IsClimbable() {
		if p.GameMode() != world.GameModeSpectator {
			if !p.Gliding() || p.onClimbableSlow(feetPos) {
				return true
			}
		}
		_, scaffolding := reg.BlockByRuntimeIDOrAir(rid).(block.Scaffolding)
		return scaffolding
	}
	if flags.EmptyCollision() || flags.FullCubeCollision() {
		return false
	}
	return p.GameMode() != world.GameModeSpectator && p.onClimbableSlow(feetPos)
}

// upwardBubblesAt reports whether a player at feetPos is in or on an upward
// bubble column.
func (p *Player) upwardBubblesAt(feetPos cube.Pos, feetRID uint32, feetLoaded bool, belowPos cube.Pos, belowRID uint32, belowLoaded bool, reg world.BlockRegistry) bool {
	if isUpwardBubbleRID(feetRID, feetLoaded, reg) {
		return true
	}
	downPos := feetPos.Side(cube.FaceDown)
	if downPos == belowPos {
		return isUpwardBubbleRID(belowRID, belowLoaded, reg)
	}
	downRID, downLoaded := p.tx.BlockRID(downPos)
	return isUpwardBubbleRID(downRID, downLoaded, reg)
}

func isUpwardBubbleRID(rid uint32, loaded bool, reg world.BlockRegistry) bool {
	if !loaded {
		return false
	}
	flags := reg.BlockFlags(rid)
	if !flags.HasEntityInsider() || !flags.LiquidDisplacing() {
		return false
	}
	c, ok := reg.BlockByRuntimeIDOrAir(rid).(block.BubbleColumn)
	return ok && !c.DragDown
}

// jumpFactorAtRID returns what the block a player is in or stands on scales
// its jump by: 0.5 for honey, 1 otherwise.
func jumpFactorAtRID(feetRID uint32, feetLoaded bool, belowRID uint32, belowLoaded bool, reg world.BlockRegistry) float64 {
	if feetLoaded && reg.BlockFlags(feetRID).IsHoneyBlock() {
		return 0.5
	}
	if belowLoaded && reg.BlockFlags(belowRID).IsHoneyBlock() {
		return 0.5
	}
	return 1
}

// bounceAt returns the speed a bouncy block below a player throws it up at,
// from the speed it fell with in the two moves before: slime gives it back
// whole to a player that does not sneak, a bed two thirds of it.
func (p *Player) bounceAt(ac *acState, belowRID uint32, belowLoaded bool, ground bool, reg world.BlockRegistry) float64 {
	if !ground || p.sneaking || !belowLoaded {
		return 0
	}
	fell := max(-ac.last.vertical, -ac.last.prevVertical, 0)
	if fell == 0 {
		return 0
	}
	if reg.BlockFlags(belowRID).EmptyCollision() {
		return 0
	}
	restitution := 0.0
	switch reg.BlockByRuntimeIDOrAir(belowRID).(type) {
	case block.Slime:
		restitution = 1
	case block.Bed:
		restitution = 2.0 / 3
	default:
		return 0
	}
	return (fell + anticheat.Gravity) * restitution
}

// groundAt reports whether a player at pos stands on a block: the box below
// its feet, 0.05 deep, holds the box of a block.
func (p *Player) groundAt(pos mgl64.Vec3) bool {
	return p.groundWithin(pos, 0, 0.05)
}

// groundWithin reports whether the box below a player at pos holds the box
// of a block, or a block that is not loaded: the box of the player, grown
// by margin to its sides and reaching depth below its feet.
func (p *Player) groundWithin(pos mgl64.Vec3, margin, depth float64) bool {
	box := Type.BBox(p).Translate(pos).GrowVec3(mgl64.Vec3{margin, 0, margin}).Extend(mgl64.Vec3{0, -depth, 0})
	maxY := min(box.Max()[1], pos[1]+0.05)
	box = cube.Box(box.Min()[0], box.Min()[1], box.Min()[2], box.Max()[0], maxY, box.Max()[2])
	low, high := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())
	if p.chunksFailed(low, high) {
		// The blocks of a chunk that failed to load are not the ground the
		// client stands on.
		return true
	}
	reg := p.tx.World().BlockRegistry()
	worldRange := p.tx.Range()
	for x := low[0]; x <= high[0]; x++ {
		for z := low[2]; z <= high[2]; z++ {
			for y := low[1]; y <= high[1]; y++ {
				bp := cube.Pos{x, y, z}
				rid, loaded := p.tx.BlockRID(bp)
				if !loaded {
					// A block the server does not have may be the ground; the
					// void below the world is not.
					if !bp.OutOfBounds(worldRange) {
						return true
					}
					continue
				}
				flags := reg.BlockFlags(rid)
				if flags.EmptyCollision() {
					continue
				}
				if flags.FullCubeCollision() {
					if cube.Box(float64(x), float64(y), float64(z), float64(x+1), float64(y+1), float64(z+1)).IntersectsWith(box) {
						return true
					}
					continue
				}
				if b, ok := p.blockAtRID(bp, rid, flags, reg); ok {
					if _, isPortal := b.(block.Portal); isPortal {
						continue
					}
					for _, bb := range b.Model().BBox(bp, p.tx) {
						if bb.Translate(bp.Vec3()).IntersectsWith(box) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// chunksFailed reports whether a chunk that holds a block from low to high
// is the empty stand-in of one that failed to load.
func (p *Player) chunksFailed(low, high cube.Pos) bool {
	first, last := world.ChunkPosition(low), world.ChunkPosition(high)
	for x := first[0]; x <= last[0]; x++ {
		for z := first[1]; z <= last[1]; z++ {
			if p.tx.ChunkFailed(world.ChunkPos{x, z}) {
				return true
			}
		}
	}
	return false
}

// restEpsilon is the most a move may rise for a player to count as not
// rising: a client sends its position as a float32.
const restEpsilon = 5e-4

// coyoteEdgeMargin is the horizontal margin granted after a client claimed
// ground on its previous move, covering edge and coyote jumps within a
// block width of support.
const coyoteEdgeMargin = 0.3

// clientGround reports whether the client of the player stood on the ground
// before its move, as the envelopes need it: whether it could jump. The
// server's own onGround is the box below the feet of the player, 0.05 deep,
// and holds for a player the blocks of both agree on. The blocks of a
// Bedrock client do not always: it stands on a layer of snow the server
// lets it sink through, and its position is a float32 that can lie a hair
// off the edge of a block. So a client also stands on the ground where its
// box, grown by Ascend.GroundMargin to its sides, touches a block, and, if
// its last move did not rise or it said it collided below in it, where a
// block is within Ascend.GroundDepth below it. After a ground claim, a
// wider horizontal margin covers edge/coyote jumps without allowing mid-air
// jumps. A client that claims ground in mid-air, or after a jump, farther
// from the blocks than that, has none.
func (p *Player) clientGround(ac *acState) bool {
	if p.onGround {
		return true
	}
	conf := ac.conf.Ascend
	pos := p.Position()
	if p.groundWithin(pos, conf.GroundMargin, 0.05) {
		return true
	}
	if ac.last.claim {
		return p.groundWithin(pos, max(conf.GroundMargin, coyoteEdgeMargin), conf.GroundDepth)
	}
	return ac.last.vertical <= restEpsilon && p.groundWithin(pos, conf.GroundMargin, conf.GroundDepth)
}

// frictionAtRID returns the friction of the block with runtime ID rid below a
// player: 0.6 except on ice, slime and honey.
func frictionAtRID(rid uint32, loaded bool, reg world.BlockRegistry) float64 {
	if !loaded || reg.BlockFlags(rid).EmptyCollision() {
		return anticheat.DefaultFriction
	}
	if f, ok := reg.BlockByRuntimeIDOrAir(rid).(block.Frictional); ok {
		return f.Friction()
	}
	return anticheat.DefaultFriction
}

// inLiquid reports whether the box of the player touches water or lava, in
// the chunks the world has loaded.
func (p *Player) inLiquid() bool {
	box := Type.BBox(p).Translate(p.Position()).Grow(-.001)
	minX, minY, minZ := int(math.Floor(box.Min()[0])), int(math.Floor(box.Min()[1])), int(math.Floor(box.Min()[2]))
	maxX, maxY, maxZ := int(math.Floor(box.Max()[0])), int(math.Floor(box.Max()[1])), int(math.Floor(box.Max()[2]))
	for x := minX; x <= maxX; x++ {
		for y := minY; y <= maxY; y++ {
			for z := minZ; z <= maxZ; z++ {
				// LiquidRID never loads or generates chunks.
				if _, ok := p.tx.LiquidRID(cube.Pos{x, y, z}); ok {
					return true
				}
			}
		}
	}
	return false
}

// recordMove keeps what the movement checks need of the move m, of delta,
// the client made, from the state st before it. If an envelope judged the move
// (speed, ascend), the next move carries what physics allowed of it at
// most, the envelope with no tolerance: a move past it that was only
// logged does not lift the envelopes after it, so that the tolerance does
// not compound tick after tick. A move the envelope did not judge, as in
// flight or in a grace period, is carried as it was.
func (ac *acState) recordMove(m client.Move, delta mgl64.Vec3, st anticheat.State, speed, ascend bool) {
	h, v := math.Hypot(delta[0], delta[2]), delta[1]
	if speed {
		h = min(h, anticheat.HorizontalAllowance(st))
	}
	if ascend && v > 0 {
		v = min(v, max(anticheat.VerticalAllowance(st), st.Step))
	}
	ac.last = lastMove{
		horizontal:   h,
		vertical:     v,
		prevVertical: ac.last.vertical,
		ground:       st.Ground,
		liquid:       st.Liquid,
		friction:     st.Friction,
		lenient:      st.Lenient,
		claim:        m.ClaimsGround && delta[1] <= st.Step,
	}
}
