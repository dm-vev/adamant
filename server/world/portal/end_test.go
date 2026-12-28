package portal_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/portal"
	"github.com/go-gl/mathgl/mgl64"
)

// ringFrame is one (position, facing) pair on an end portal ring.
type ringFrame struct {
	pos    cube.Pos
	facing cube.Direction
}

// buildEndPortalRing places a complete twelve-frame end portal ring around center, with every frame holding an eye
// and facing the centre.
func buildEndPortalRing(tx *world.Tx, center cube.Pos) {
	for _, fp := range endPortalRingFrames(center) {
		tx.SetBlock(fp.pos, block.EndPortalFrame{Facing: fp.facing, Eye: true}, nil)
	}
}

// endRingOffsets is a hand-written oracle of the twelve (offset from centre, facing) pairs of a valid ring,
// independent of the production ring geometry.
var endRingOffsets = []ringFrame{
	{cube.Pos{-1, 0, -2}, cube.South}, {cube.Pos{0, 0, -2}, cube.South}, {cube.Pos{1, 0, -2}, cube.South},
	{cube.Pos{2, 0, -1}, cube.West}, {cube.Pos{2, 0, 0}, cube.West}, {cube.Pos{2, 0, 1}, cube.West},
	{cube.Pos{1, 0, 2}, cube.North}, {cube.Pos{0, 0, 2}, cube.North}, {cube.Pos{-1, 0, 2}, cube.North},
	{cube.Pos{-2, 0, 1}, cube.East}, {cube.Pos{-2, 0, 0}, cube.East}, {cube.Pos{-2, 0, -1}, cube.East},
}

// endPortalRingFrames returns the twelve (frame position, facing) pairs of a valid ring around center.
func endPortalRingFrames(center cube.Pos) []ringFrame {
	frames := make([]ringFrame, len(endRingOffsets))
	for i, f := range endRingOffsets {
		frames[i] = ringFrame{pos: center.Add(f.pos), facing: f.facing}
	}
	return frames
}

// interiorPositions returns the 3x3 interior block positions around center.
func interiorPositions(center cube.Pos) []cube.Pos {
	out := make([]cube.Pos, 0, 9)
	for dx := -1; dx <= 1; dx++ {
		for dz := -1; dz <= 1; dz++ {
			out = append(out, center.Add(cube.Pos{dx, 0, dz}))
		}
	}
	return out
}

func TestActivateEndPortal(t *testing.T) {
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })

	center := cube.Pos{8, 10, 8}
	mustDo(t, w, func(tx *world.Tx) {
		buildEndPortalRing(tx, center)

		first := endPortalRingFrames(center)[0]
		if !portal.ActivateEndPortal(tx, first.pos) {
			t.Fatal("ActivateEndPortal() = false on a complete ring, want true")
		}
		for _, p := range interiorPositions(center) {
			if _, ok := tx.Block(p).(block.EndPortal); !ok {
				t.Fatalf("interior block at %v = %T, want block.EndPortal", p, tx.Block(p))
			}
		}
	})
}

func TestActivateEndPortalMissingEye(t *testing.T) {
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })

	center := cube.Pos{8, 10, 8}
	mustDo(t, w, func(tx *world.Tx) {
		buildEndPortalRing(tx, center)

		frames := endPortalRingFrames(center)
		broken := frames[5]
		tx.SetBlock(broken.pos, block.EndPortalFrame{Facing: broken.facing, Eye: false}, nil)

		if portal.ActivateEndPortal(tx, frames[0].pos) {
			t.Fatal("ActivateEndPortal() = true with one missing eye, want false")
		}
		for _, p := range interiorPositions(center) {
			if _, ok := tx.Block(p).(block.EndPortal); ok {
				t.Fatalf("interior block at %v became EndPortal despite incomplete ring", p)
			}
		}
	})
}

func TestActivateEndPortalWrongFacing(t *testing.T) {
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })

	center := cube.Pos{8, 10, 8}
	mustDo(t, w, func(tx *world.Tx) {
		buildEndPortalRing(tx, center)

		frames := endPortalRingFrames(center)
		bad := frames[3]
		tx.SetBlock(bad.pos, block.EndPortalFrame{Facing: bad.facing.Opposite(), Eye: true}, nil)

		if portal.ActivateEndPortal(tx, frames[0].pos) {
			t.Fatal("ActivateEndPortal() = true with one mis-facing frame, want false")
		}
	})
}

func TestEnderEyeCompletesRing(t *testing.T) {
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })

	center := cube.Pos{8, 10, 8}
	mustDo(t, w, func(tx *world.Tx) {
		frames := endPortalRingFrames(center)
		for i, fp := range frames {
			tx.SetBlock(fp.pos, block.EndPortalFrame{Facing: fp.facing, Eye: i != 0}, nil)
		}

		first := frames[0]
		ctx := &item.UseContext{}
		if !(item.EnderEye{}).UseOnBlock(first.pos, cube.FaceUp, cube.Pos{}.Vec3(), tx, nil, ctx) {
			t.Fatal("EnderEye.UseOnBlock() = false on the last empty frame, want true")
		}
		if ctx.CountSub != 1 {
			t.Fatalf("EnderEye.UseOnBlock() subtracted %d items, want 1", ctx.CountSub)
		}
		frame := tx.Block(first.pos).(block.EndPortalFrame)
		if got := frame.ComparatorOutput(tx, first.pos); got != 15 {
			t.Fatalf("EndPortalFrame.ComparatorOutput() = %d, want 15", got)
		}
		for _, p := range interiorPositions(center) {
			if _, ok := tx.Block(p).(block.EndPortal); !ok {
				t.Fatalf("interior block at %v = %T, want block.EndPortal", p, tx.Block(p))
			}
		}
	})
}

func TestEndSpawnPositionMatchesEntityTransitions(t *testing.T) {
	for _, test := range []struct {
		player bool
		want   mgl64.Vec3
	}{
		{player: true, want: mgl64.Vec3{100.5, 49, 0.5}},
		{player: false, want: mgl64.Vec3{100.5, 50, 0.5}},
	} {
		if got := portal.EndSpawnPosition(test.player); !got.ApproxEqual(test.want) {
			t.Errorf("EndSpawnPosition(%t) = %v, want %v", test.player, got, test.want)
		}
	}
}

func TestGenerateEndSpawnPlatformClearsThreeLayers(t *testing.T) {
	w := world.New()
	t.Cleanup(func() { _ = w.Close() })

	mustDo(t, w, func(tx *world.Tx) {
		for y := 49; y <= 52; y++ {
			tx.SetBlock(cube.Pos{100, y, 0}, block.Obsidian{}, nil)
		}
		portal.GenerateEndSpawnPlatform(tx)

		for y := 49; y <= 51; y++ {
			if _, ok := tx.Block(cube.Pos{100, y, 0}).(block.Air); !ok {
				t.Fatalf("block at y=%d = %T, want block.Air", y, tx.Block(cube.Pos{100, y, 0}))
			}
		}
		if _, ok := tx.Block(cube.Pos{100, 52, 0}).(block.Obsidian); !ok {
			t.Fatalf("block at y=52 = %T, want block.Obsidian", tx.Block(cube.Pos{100, 52, 0}))
		}
	})
}

func TestDeactivateEndPortal(t *testing.T) {
	center := cube.Pos{8, 10, 8}
	setup := func(t *testing.T, tx *world.Tx) []ringFrame {
		t.Helper()
		buildEndPortalRing(tx, center)
		frames := endPortalRingFrames(center)
		if !portal.ActivateEndPortal(tx, frames[0].pos) {
			t.Fatal("ActivateEndPortal() = false, want true")
		}
		return frames
	}

	t.Run("intact_portal_preserved", func(t *testing.T) {
		w := world.New()
		t.Cleanup(func() { _ = w.Close() })
		mustDo(t, w, func(tx *world.Tx) {
			setup(t, tx)
			if portal.DeactivateEndPortal(tx, center) {
				t.Fatal("DeactivateEndPortal() = true on intact portal, want false")
			}
			for _, p := range interiorPositions(center) {
				if _, ok := tx.Block(p).(block.EndPortal); !ok {
					t.Fatalf("interior block at %v = %T, want block.EndPortal", p, tx.Block(p))
				}
			}
		})
	})

	t.Run("broken_frame_deactivates_all", func(t *testing.T) {
		w := world.New()
		t.Cleanup(func() { _ = w.Close() })
		mustDo(t, w, func(tx *world.Tx) {
			frames := setup(t, tx)
			tx.SetBlock(frames[1].pos, nil, nil)
			if !portal.DeactivateEndPortal(tx, frames[1].pos) {
				t.Fatal("DeactivateEndPortal() = false with missing frame, want true")
			}
			for _, p := range interiorPositions(center) {
				if _, ok := tx.Block(p).(block.EndPortal); ok {
					t.Fatalf("interior block at %v remained EndPortal after frame break", p)
				}
			}
		})
	})

	t.Run("broken_interior_deactivates_remaining", func(t *testing.T) {
		w := world.New()
		t.Cleanup(func() { _ = w.Close() })
		mustDo(t, w, func(tx *world.Tx) {
			setup(t, tx)
			tx.SetBlock(center, nil, nil)
			if !portal.DeactivateEndPortal(tx, center) {
				t.Fatal("DeactivateEndPortal() = false with broken interior, want true")
			}
			for _, p := range interiorPositions(center) {
				if _, ok := tx.Block(p).(block.EndPortal); ok {
					t.Fatalf("interior block at %v remained EndPortal after interior break", p)
				}
			}
		})
	})
}

func TestDeactivateEndPortalPreservesEndExitFountain(t *testing.T) {
	w := world.Config{Dim: world.End, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	origin := cube.Pos{0, 64, 0}
	var portalBlocks []cube.Pos
	mustDo(t, w, func(tx *world.Tx) {
		for z := -4; z <= 4; z++ {
			for x := -4; x <= 4; x++ {
				distance := float64(x*x + z*z)
				inside := distance < 2.5*2.5
				if !inside && distance >= 3.5*3.5 {
					continue
				}
				pos := origin.Add(cube.Pos{x, 0, z})
				if !inside {
					tx.SetBlock(pos, block.Bedrock{}, nil)
				} else if x != 0 || z != 0 {
					tx.SetBlock(pos, block.EndPortal{}, nil)
					portalBlocks = append(portalBlocks, pos)
				}
			}
		}
		tx.SetBlock(origin, block.Bedrock{}, nil)
		if len(portalBlocks) != 20 {
			t.Fatalf("exit fountain has %d EndPortal blocks, want 20", len(portalBlocks))
		}

		for _, p := range portalBlocks {
			if portal.DeactivateEndPortal(tx, p) {
				t.Fatalf("DeactivateEndPortal(%v) = true on End exit fountain, want false", p)
			}
		}
		for _, p := range portalBlocks {
			if _, ok := tx.Block(p).(block.EndPortal); !ok {
				t.Fatalf("exit fountain block at %v = %T, want block.EndPortal", p, tx.Block(p))
			}
		}
	})
}
