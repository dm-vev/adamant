package player

import (
	"fmt"
	"math"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// movementChecked reports whether the movement checks judge a move m of the
// player: not in a grace period, a loading screen, a vehicle, a bed or
// death.
func (p *Player) movementChecked(ac *acState, m client.Move) bool {
	if m.Loading || m.Riding || p.inGrace(ac) || p.Dead() || p.immobile || p.sleeping || p.Riding() != nil {
		return false
	}
	return true
}

// moveVerdict is what the movement checks made of a move: refused, the
// client set back or the player kicked; keepFall, the move is applied but
// does not reset the fall distance.
type moveVerdict struct {
	refused, keepFall bool
}

// checkMove runs the movement checks on a move of delta of the client,
// whose state before it is st. The first setback stops the checks; those
// that only log go on.
func (p *Player) checkMove(ac *acState, m client.Move, delta mgl64.Vec3, st anticheat.State) moveVerdict {
	if !p.movementChecked(ac, m) {
		return moveVerdict{}
	}
	// The checks that judge a move against the blocks wait for the chunks
	// they would read: where the server lacks the blocks a client stands on,
	// it cannot tell it from a cheat.
	trusted := p.blocksTrusted(m)
	if !trusted {
		ac.hover = 0
	}
	// NoClip first: a move into blocks is set back before it is judged by
	// how fast it went.
	if trusted && p.checkNoClip(ac, m) || p.checkSpeed(ac, m, delta, st) || trusted && p.checkFly(ac, m, delta, st.Levitation) {
		return moveVerdict{refused: true}
	}
	verdict := p.checkAscend(ac, m, delta, st)
	if verdict.refused || trusted && p.checkPhase(ac, m, delta) {
		return moveVerdict{refused: true}
	}
	return verdict
}

// maxTrustedChunks is how many chunks wide a move may be for blocksTrusted
// to look at the chunks it crosses: a longer one is not a walk.
const maxTrustedChunks = 4

// blocksTrusted reports whether the server has the blocks that judging the
// move m of the player reads: every chunk the box of the player touches,
// before and after the move and a block around, is loaded, generated, and
// not the empty stand-in of a chunk that failed to load. A move too long to
// be a walk is not.
func (p *Player) blocksTrusted(m client.Move) bool {
	box := Type.BBox(p)
	from, to := p.Position(), m.Position
	if !finiteVec3(from) || !finiteVec3(to) || math.Abs(to[0]-from[0]) > 64 || math.Abs(to[1]-from[1]) > 64 || math.Abs(to[2]-from[2]) > 64 {
		return false
	}
	lo := cube.PosFromVec3(mgl64.Vec3{min(from[0], to[0]) + box.Min()[0] - 1, 0, min(from[2], to[2]) + box.Min()[2] - 1})
	hi := cube.PosFromVec3(mgl64.Vec3{max(from[0], to[0]) + box.Max()[0] + 1, 0, max(from[2], to[2]) + box.Max()[2] + 1})
	first, last := world.ChunkPosition(lo), world.ChunkPosition(hi)
	if int64(last[0])-int64(first[0]) >= maxTrustedChunks || int64(last[1])-int64(first[1]) >= maxTrustedChunks {
		return false
	}
	for x := first[0]; x <= last[0]; x++ {
		for z := first[1]; z <= last[1]; z++ {
			pos := world.ChunkPos{x, z}
			if loaded, ready := p.tx.ChunkState(pos); !loaded || !ready || p.tx.ChunkFailed(pos) {
				return false
			}
		}
	}
	return true
}

// elytraGliding reports whether the player is gliding with a usable elytra equipped.
func (p *Player) elytraGliding() bool {
	if !p.Gliding() {
		return false
	}
	chest := p.Armour().Chestplate()
	_, ok := chest.Item().(item.Elytra)
	return ok && chest.Durability() >= 2
}

// ascendJudged reports whether Ascend judges a move m of the player: the
// movement checks do, the player is not exempt, and it may not fly and
// neither flies nor glides.
func (p *Player) ascendJudged(ac *acState, m client.Move) bool {
	return p.movementChecked(ac, m) && p.checks(ac, anticheat.Ascend) && !p.GameMode().AllowsFlying() && !p.Flying() && !p.elytraGliding()
}

// checkAscend holds the vertical part of a move to the envelope of a jump,
// a step, a climb, a rise in a liquid, a bounce or an impulse, with the
// epsilon of Ascend, and catches the up-blips of NoFall: a rise while
// nothing holds the player up and gravity has it fall. A move that ends on
// the ground may step up StepHeight, as Java steps up a falling player
// that lands. With the action cancel, the move is applied but does not
// reset the fall distance, as a NoFall up-blip would.
func (p *Player) checkAscend(ac *acState, m client.Move, delta mgl64.Vec3, st anticheat.State) moveVerdict {
	dy := delta[1]
	if dy <= 0 || !p.ascendJudged(ac, m) {
		return moveVerdict{}
	}
	eps := ac.conf.Ascend.Epsilon
	allowed := anticheat.VerticalAllowance(st)
	landed := dy <= st.Step && p.groundAt(m.Position)
	if landed {
		allowed = max(allowed, st.Step)
	}
	var act anticheat.Action
	switch {
	case dy > allowed+eps:
		act = p.violate(ac, anticheat.Ascend, "envelope", dy-allowed-eps, fmt.Sprintf("%.3f > %.3f", dy, allowed+eps))
	case !landed && !st.Supported() && st.Impulse[1] <= 0 && anticheat.AirborneVertical(st) < -eps:
		act = p.violate(ac, anticheat.Ascend, "blip", dy, fmt.Sprintf("+%.3f falling at %.3f", dy, anticheat.AirborneVertical(st)))
	default:
		return moveVerdict{}
	}
	switch act {
	case anticheat.Cancel:
		return moveVerdict{keepFall: true}
	case anticheat.Setback, anticheat.Kick:
		return moveVerdict{refused: p.actOnMove(ac, m, act, p.Position())}
	}
	return moveVerdict{}
}

// speedJudged reports whether Speed judges a move m of the player: the
// movement checks do, the player is not exempt, and it neither flies with
// a flight the server granted nor glides.
func (p *Player) speedJudged(ac *acState, m client.Move) bool {
	return p.movementChecked(ac, m) && p.checks(ac, anticheat.Speed) && !p.Flying() && !p.elytraGliding()
}

// checkSpeed holds the horizontal part of a move to the envelope of Java's
// travel, with the tolerance and the epsilon of Speed.
func (p *Player) checkSpeed(ac *acState, m client.Move, delta mgl64.Vec3, st anticheat.State) (refused bool) {
	if !p.speedJudged(ac, m) {
		return false
	}
	h := math.Hypot(delta[0], delta[2])
	allowed := anticheat.Allowed(anticheat.HorizontalAllowance(st), ac.conf.Speed.Tolerance, ac.conf.Speed.Epsilon)
	if h <= allowed {
		return false
	}
	return p.actOnMove(ac, m, p.violate(ac, anticheat.Speed, "envelope", h-allowed, fmt.Sprintf("%.3f > %.3f", h, allowed)), p.Position())
}

// actOnMove takes the action a movement check returned on a move m:
// a setback puts the client back at pos. It reports whether the move was
// refused.
func (p *Player) actOnMove(ac *acState, m client.Move, act anticheat.Action, pos mgl64.Vec3) bool {
	switch act {
	case anticheat.Setback:
		p.setBack(ac, pos, m.Tick)
		return true
	case anticheat.Kick:
		return true
	}
	return false
}

// supportResendTicks is how often the blocks below a hovering player are
// resent at most, as Java's forceSendPlayerSupportBlocks does.
const supportResendTicks = 200

// checkFly holds a move to Java's floating rule, counted per client move: a
// move that does not descend by HoverDescent, of a player with nothing but
// air around and 0.55 below it, floats, and more than HoverTicks such moves
// in a row (eight times as many under Slow Falling) violate Fly. The
// setback puts the player where it last had blocks around it, after the
// blocks below it are resent if ResendSupport, which heals a ghost block.
// A player that may fly, levitates, glides or flies is not judged.
func (p *Player) checkFly(ac *acState, m client.Move, delta mgl64.Vec3, levitation int) (refused bool) {
	if !p.checks(ac, anticheat.Fly) || p.GameMode().AllowsFlying() || p.Flying() || p.elytraGliding() || levitation > 0 {
		ac.hover = 0
		return false
	}
	onlyAir := p.onlyAirAround(m.Position)
	if !onlyAir {
		ac.hover = 0
		ac.support, ac.supported = m.Position, true
		return false
	}
	if delta[1] < -ac.conf.Fly.HoverDescent {
		ac.hover = 0
		return false
	}
	ac.hover++
	_, slow := p.Effect(effect.SlowFalling)
	limit := anticheat.HoverLimit(ac.conf.Fly.HoverTicks, slow)
	if ac.hover <= limit {
		return false
	}
	act := p.violate(ac, anticheat.Fly, "hover", float64(ac.hover-limit), fmt.Sprintf("%d moves floating > %d", ac.hover, limit))
	if act == anticheat.Setback {
		if ac.conf.Fly.ResendSupport && (ac.supportResent == 0 || p.tickCount-ac.supportResent >= supportResendTicks) {
			ac.supportResent = p.tickCount
			p.resendBlocksBelow(m.Position)
		}
		target := p.Position()
		if ac.supported {
			target = ac.support
		}
		ac.hover = 0
		p.setBack(ac, target, m.Tick)
		return true
	}
	return act == anticheat.Kick
}

// floatBox returns the box Java's noBlocksAround looks in for a player at
// pos: its box grown by 0.0625 and reaching 0.55 lower.
func (p *Player) floatBox(pos mgl64.Vec3) cube.BBox {
	return Type.BBox(p).Translate(pos).Grow(0.0625).Extend(mgl64.Vec3{0, -0.55, 0})
}

// onlyAirAround reports whether nothing but air is around a player at pos,
// as Java's noBlocksAround judges it: no block and no liquid in floatBox.
// An unloaded block counts as one.
func (p *Player) onlyAirAround(pos mgl64.Vec3) bool {
	box := p.floatBox(pos)
	low, high := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())
	airRID := p.tx.World().BlockRegistry().AirRuntimeID()
	for x := low[0]; x <= high[0]; x++ {
		for y := low[1]; y <= high[1]; y++ {
			for z := low[2]; z <= high[2]; z++ {
				bp := cube.Pos{x, y, z}
				rid, loaded := p.tx.BlockRID(bp)
				if !loaded || rid != airRID {
					return false
				}
				if _, liquid := p.tx.LiquidRID(bp); liquid {
					return false
				}
			}
		}
	}
	return true
}

// resendBlocksBelow resends the blocks below a player at pos, which its
// client may hold for others.
func (p *Player) resendBlocksBelow(pos mgl64.Vec3) {
	box := p.floatBox(pos)
	low, high := cube.PosFromVec3(box.Min()), cube.PosFromVec3(box.Max())
	for x := low[0]; x <= high[0]; x++ {
		for z := low[2]; z <= high[2]; z++ {
			for y := low[1] - 1; y <= low[1]; y++ {
				p.resendNearbyBlock(cube.Pos{x, y, z})
			}
		}
	}
}

// refuseFlightToggle counts a flight the client of the player asked for in
// a game mode without flight as a violation of Fly. The game refuses it
// whatever the action of the check; a change of game mode the client may
// not have seen yet is not counted.
func (p *Player) refuseFlightToggle() {
	ac := p.anticheat()
	if !p.checks(ac, anticheat.Fly) || p.inGrace(ac) {
		return
	}
	p.violate(ac, anticheat.Fly, "toggle", 1, "flight asked for in a game mode without it")
}
