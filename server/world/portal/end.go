package portal

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// endSpawnX, endSpawnY and endSpawnZ are the centre of the End arrival platform.
const (
	endSpawnX = 100
	endSpawnY = 49
	endSpawnZ = 0
)

// EndSpawnPosition returns the Java End-platform arrival position. Players are placed at y=49; other entities are placed
// at y=50.
func EndSpawnPosition(player bool) mgl64.Vec3 {
	y := endSpawnY + 1
	if player {
		y = endSpawnY
	}
	return mgl64.Vec3{float64(endSpawnX) + 0.5, float64(y), float64(endSpawnZ) + 0.5}
}

// GenerateEndSpawnPlatform builds the 5x5 obsidian arrival platform at (100, 48, 0) and clears the 5x5x3 air column
// above it. It runs on every travel into the End, matching vanilla's unconditional regeneration.
func GenerateEndSpawnPlatform(tx *world.Tx) {
	ob := obsidian()
	for dx := -2; dx <= 2; dx++ {
		for dz := -2; dz <= 2; dz++ {
			tx.SetBlock(cube.Pos{endSpawnX + dx, endSpawnY - 1, endSpawnZ + dz}, ob, nil)
			for dy := 0; dy < 3; dy++ {
				tx.SetBlock(cube.Pos{endSpawnX + dx, endSpawnY + dy, endSpawnZ + dz}, nil, nil)
			}
		}
	}
}

// endRingFrame is one of the twelve canonical ring positions and the Facing each frame must have.
type endRingFrame struct {
	pos    cube.Pos
	facing cube.Direction
}

// endFrameBlock is implemented by block.EndPortalFrame, which cannot be imported here directly.
type endFrameBlock interface {
	world.Block
	EndPortalFrameState() (eye bool, facing cube.Direction)
}

// ActivateEndPortal fills the 3x3 interior with end_portal blocks if a complete twelve-frame ring exists around the
// frame at the position passed. All twelve frames must hold an eye and face toward the centre, as in vanilla.
func ActivateEndPortal(tx *world.Tx, framePos cube.Pos) bool {
	f, ok := tx.Block(framePos).(endFrameBlock)
	if !ok {
		return false
	}
	_, facing := f.EndPortalFrameState()

	// The frame may be the left, middle or right of its side: walk inward twice, then try the three candidate centres.
	inward, tangent := facing.Face(), facing.RotateRight().Face()
	base := framePos.Side(inward).Side(inward)
	for _, center := range []cube.Pos{base.Side(tangent.Opposite()), base, base.Side(tangent)} {
		interior, ok := matchEndRing(tx, center)
		if !ok {
			continue
		}
		ep := endPortal()
		active := true
		for _, pos := range interior {
			if tx.Block(pos) != ep {
				active = false
				break
			}
		}
		if active {
			return false
		}
		ctx := tx.Event()
		positions := append([]cube.Pos(nil), interior...)
		if tx.World().Handler().HandlePortalActivate(ctx, world.End, positions); ctx.Cancelled() {
			return false
		}
		for _, pos := range interior {
			if tx.Block(pos) != ep {
				tx.SetBlock(pos, ep, nil)
			}
		}
		return true
	}
	return false
}

// matchEndRing returns the 3x3 interior positions if the twelve canonical ring positions around centre all hold
// matching frames.
func matchEndRing(tx *world.Tx, center cube.Pos) ([]cube.Pos, bool) {
	for _, want := range expectedEndRingFrames(center) {
		b, ok := tx.Block(want.pos).(endFrameBlock)
		if !ok {
			return nil, false
		}
		eye, facing := b.EndPortalFrameState()
		if !eye || facing != want.facing {
			return nil, false
		}
	}
	return endRingInterior(center), true
}

// expectedEndRingFrames returns the twelve (position, facing) pairs a complete ring around the centre must have, with
// every frame facing toward the centre.
func expectedEndRingFrames(center cube.Pos) []endRingFrame {
	frames := make([]endRingFrame, 0, 12)
	for _, side := range cube.Directions() {
		base := center.Side(side.Face()).Side(side.Face())
		tangent := side.RotateRight().Face()
		inward := side.Opposite()
		for _, pos := range []cube.Pos{base.Side(tangent.Opposite()), base, base.Side(tangent)} {
			frames = append(frames, endRingFrame{pos: pos, facing: inward})
		}
	}
	return frames
}

// endRingInterior returns the nine 3x3 interior positions on the y plane of centre.
func endRingInterior(center cube.Pos) []cube.Pos {
	out := make([]cube.Pos, 0, 9)
	for dx := -1; dx <= 1; dx++ {
		for dz := -1; dz <= 1; dz++ {
			out = append(out, center.Add(cube.Pos{dx, 0, dz}))
		}
	}
	return out
}

// endPortal returns the end_portal block.
func endPortal() world.Block {
	p, ok := world.BlockByName("minecraft:end_portal", nil)
	if !ok {
		panic("could not find end_portal block")
	}
	return p
}

// maxEndPortalScan bounds the horizontal flood fill when validating a connected End portal component.
const maxEndPortalScan = 64

// DeactivateEndPortal removes any connected horizontal End portal component at or adjacent to pos whose 3x3 shape or
// twelve-frame ring is no longer intact, while preserving bedrock-framed exit fountains in the End.
func DeactivateEndPortal(tx *world.Tx, pos cube.Pos) bool {
	ep := endPortal()
	seeds := make([]cube.Pos, 0, 5)
	if tx.Block(pos) == ep {
		seeds = append(seeds, pos)
	}
	for _, dir := range cube.Directions() {
		n := pos.Side(dir.Face())
		if tx.Block(n) == ep {
			seeds = append(seeds, n)
		}
	}
	if len(seeds) == 0 {
		return false
	}
	visited := make(map[cube.Pos]struct{}, len(seeds))
	deactivated := false
	inEnd := tx.World().Dimension() == world.End
	for _, seed := range seeds {
		if _, seen := visited[seed]; seen {
			continue
		}
		component, minX, maxX, minZ, maxZ := scanEndPortalComponent(tx, ep, seed, visited)
		if inEnd && isEndExitFountain(tx, ep, component) {
			continue
		}
		if len(component) == 9 && maxX-minX == 2 && maxZ-minZ == 2 {
			if _, ok := matchEndRing(tx, cube.Pos{minX + 1, pos.Y(), minZ + 1}); ok {
				continue
			}
		}
		for _, p := range component {
			tx.SetBlock(p, nil, nil)
		}
		deactivated = true
	}
	return deactivated
}

// isEndExitFountain reports whether component is framed by bedrock without any adjacent end portal frames, matching the
// Ender Dragon's exit fountain in the End.
func isEndExitFountain(tx *world.Tx, ep world.Block, component []cube.Pos) bool {
	hasBedrock := false
	for _, p := range component {
		for _, dir := range cube.Directions() {
			b := tx.Block(p.Side(dir.Face()))
			if b == ep {
				continue
			}
			if _, frame := b.(endFrameBlock); frame {
				return false
			}
			if name, _ := b.EncodeBlock(); name == "minecraft:bedrock" {
				hasBedrock = true
			}
		}
	}
	return hasBedrock
}

// scanEndPortalComponent flood-fills horizontally from seed across connected end_portal blocks up to maxEndPortalScan.
func scanEndPortalComponent(tx *world.Tx, ep world.Block, seed cube.Pos, visited map[cube.Pos]struct{}) (component []cube.Pos, minX, maxX, minZ, maxZ int) {
	queue := []cube.Pos{seed}
	visited[seed] = struct{}{}
	minX, maxX = seed.X(), seed.X()
	minZ, maxZ = seed.Z(), seed.Z()
	for len(queue) > 0 && len(component) < maxEndPortalScan {
		cur := queue[0]
		queue = queue[1:]
		component = append(component, cur)
		minX, maxX = min(minX, cur.X()), max(maxX, cur.X())
		minZ, maxZ = min(minZ, cur.Z()), max(maxZ, cur.Z())
		if len(component) >= maxEndPortalScan {
			break
		}
		for _, dir := range cube.Directions() {
			n := cur.Side(dir.Face())
			if _, seen := visited[n]; seen || tx.Block(n) != ep {
				continue
			}
			visited[n] = struct{}{}
			queue = append(queue, n)
		}
	}
	return component, minX, maxX, minZ, maxZ
}
