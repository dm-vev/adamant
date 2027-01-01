package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

func TestMovementIgnoresPortalBlock(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, block.Portal{Axis: cube.Z}, nil)
		area := cube.Box(-0.5, 64, -0.5, 1.5, 66, 1.5)
		if got := blockBBoxsAround(tx, area, nil); len(got) != 0 {
			t.Fatalf("blockBBoxsAround(tx) returned %v for portal, want empty", got)
		}
		// Generic BlockSource fallback path.
		var src world.BlockSource = &portalOnlySource{pos: pos, b: block.Portal{Axis: cube.Z}}
		if got := blockBBoxsAround(src, area, nil); len(got) != 0 {
			t.Fatalf("blockBBoxsAround(source) returned %v for portal, want empty", got)
		}
		// Prefetched collision filtering path used by MobAI.
		prefetched := []cube.BBox{cube.Box(0.375, 64, 0, 0.625, 65, 1)}
		if got := filterPortalBoxes(tx, prefetched); len(got) != 0 {
			t.Fatalf("filterPortalBoxes returned %v for portal, want empty", got)
		}
	})
}

type portalOnlySource struct {
	pos cube.Pos
	b   world.Block
}

func (s *portalOnlySource) Block(p cube.Pos) world.Block {
	if p == s.pos {
		return s.b
	}
	return block.Air{}
}

func (s *portalOnlySource) Liquid(cube.Pos) (world.Liquid, bool) {
	return nil, false
}

func (s *portalOnlySource) Light(cube.Pos) uint8 { return 0 }
