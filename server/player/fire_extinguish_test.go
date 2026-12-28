package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/particle"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type fireExtinguishRecorder struct {
	NopHandler
	positions []cube.Pos
	cancel    bool
}

func (h *fireExtinguishRecorder) HandleFireExtinguish(ctx *Context, pos cube.Pos) {
	h.positions = append(h.positions, pos)
	if h.cancel {
		ctx.Cancel()
	}
}

func countFireExtinguishSound(viewer *clienttest.Recorder, wantPos mgl64.Vec3) int {
	var count int
	for _, call := range viewer.CallsTo("ViewSound") {
		if len(call.Args) < 2 {
			continue
		}
		if _, ok := call.Args[1].(sound.FireExtinguish); !ok {
			continue
		}
		if pos, ok := call.Args[0].(mgl64.Vec3); ok && pos == wantPos {
			count++
		}
	}
	return count
}

func countBlockBreakParticle(viewer *clienttest.Recorder) int {
	var count int
	for _, call := range viewer.CallsTo("ViewParticle") {
		if len(call.Args) >= 2 {
			if _, ok := call.Args[1].(particle.BlockBreak); ok {
				count++
			}
		}
	}
	return count
}

func TestDirectClickFireExtinguishesCleanly(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		mode   world.GameMode
		action func(p *Player, pos cube.Pos)
	}{
		{"survival start breaking", world.GameModeSurvival, func(p *Player, pos cube.Pos) { p.StartBreaking(pos, cube.FaceUp) }},
		{"creative start breaking", world.GameModeCreative, func(p *Player, pos cube.Pos) { p.StartBreaking(pos, cube.FaceUp) }},
		{"survival break block", world.GameModeSurvival, func(p *Player, pos cube.Pos) { p.BreakBlock(pos) }},
		{"creative break block", world.GameModeCreative, func(p *Player, pos cube.Pos) { p.BreakBlock(pos) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, viewer := clientTestWorld(t)
			supportPos := cube.Pos{1, 100, 0}
			firePos := supportPos.Side(cube.FaceUp)
			h := &fireExtinguishRecorder{}
			withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
				p.SetGameMode(tc.mode)
				p.Handle(h)
				tx.SetBlock(supportPos, block.Stone{}, nil)
				tx.SetBlock(firePos, block.Fire{}, nil)
				shears := item.NewStack(item.Shears{}, 1)
				p.SetHeldItems(shears, item.Stack{})
				viewer.Reset()

				tc.action(p, firePos)

				if _, air := tx.Block(firePos).(block.Air); !air {
					t.Fatalf("fire at %v was not extinguished: got %T", firePos, tx.Block(firePos))
				}
				if _, ok := tx.Block(supportPos).(block.Stone); !ok {
					t.Fatalf("support block at %v was changed: got %T", supportPos, tx.Block(supportPos))
				}
				if held, _ := p.HeldItems(); held.Durability() != shears.Durability() {
					t.Fatalf("tool durability changed: got %d want %d", held.Durability(), shears.Durability())
				}
			})
			if len(h.positions) != 1 || h.positions[0] != firePos {
				t.Fatalf("HandleFireExtinguish positions = %v, want [%v]", h.positions, firePos)
			}
			if got := countFireExtinguishSound(viewer, firePos.Vec3Centre()); got != 1 {
				t.Fatalf("FireExtinguish sound at %v count = %d, want 1", firePos.Vec3Centre(), got)
			}
			if got := countBlockBreakParticle(viewer); got != 0 {
				t.Fatalf("BlockBreak particle count = %d, want 0", got)
			}
		})
	}
}

func TestStartBreakingSupportBlockExtinguishesFire(t *testing.T) {
	t.Parallel()
	w, viewer := clientTestWorld(t)
	supportPos := cube.Pos{1, 100, 0}
	firePos := supportPos.Side(cube.FaceUp)
	h := &fireExtinguishRecorder{}
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		p.SetGameMode(world.GameModeSurvival)
		p.Handle(h)
		tx.SetBlock(supportPos, block.Stone{}, nil)
		p.StartBreaking(supportPos, cube.FaceUp)
		if !p.breaking || p.breakingPos != supportPos {
			t.Fatalf("expected player to be breaking %v, got breaking=%v pos=%v", supportPos, p.breaking, p.breakingPos)
		}
		tx.SetBlock(firePos, block.Fire{}, nil)
		viewer.Reset()

		// Clicking the supporting block while already breaking it must extinguish
		// the fire on top and abort breaking instead of hitting the early return.
		p.StartBreaking(supportPos, cube.FaceUp)

		if p.breaking {
			t.Fatal("expected breaking to be aborted when extinguishing fire on support block")
		}
		if _, air := tx.Block(firePos).(block.Air); !air {
			t.Fatalf("fire at %v was not extinguished: got %T", firePos, tx.Block(firePos))
		}
		if _, ok := tx.Block(supportPos).(block.Stone); !ok {
			t.Fatalf("support block at %v was broken: got %T", supportPos, tx.Block(supportPos))
		}
	})
	if len(h.positions) != 1 || h.positions[0] != firePos {
		t.Fatalf("HandleFireExtinguish positions = %v, want [%v]", h.positions, firePos)
	}
	if got := countFireExtinguishSound(viewer, firePos.Vec3Centre()); got != 1 {
		t.Fatalf("FireExtinguish sound at %v count = %d, want 1", firePos.Vec3Centre(), got)
	}
}

func TestFireExtinguishCancelledKeepsFire(t *testing.T) {
	t.Parallel()
	w, viewer := clientTestWorld(t)
	supportPos := cube.Pos{1, 100, 0}
	firePos := supportPos.Side(cube.FaceUp)
	h := &fireExtinguishRecorder{cancel: true}
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		p.SetGameMode(world.GameModeSurvival)
		p.Handle(h)
		tx.SetBlock(supportPos, block.Stone{}, nil)
		tx.SetBlock(firePos, block.Fire{}, nil)
		viewer.Reset()

		p.StartBreaking(firePos, cube.FaceUp)

		if _, ok := tx.Block(firePos).(block.Fire); !ok {
			t.Fatalf("cancelled fire extinguish removed fire: got %T", tx.Block(firePos))
		}
	})
	if got := countFireExtinguishSound(viewer, firePos.Vec3Centre()); got != 0 {
		t.Fatalf("cancelled fire extinguish played %d sounds, want 0", got)
	}
}
