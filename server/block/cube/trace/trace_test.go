package trace

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

func TestTraverseBlocksTerminatesOnInvalidAndHugeCoords(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		start, end mgl64.Vec3
	}{
		{"nan_start", mgl64.Vec3{math.NaN(), 0, 0}, mgl64.Vec3{1, 0, 0}},
		{"nan_end", mgl64.Vec3{0, 0, 0}, mgl64.Vec3{0, math.NaN(), 0}},
		{"inf_start", mgl64.Vec3{math.Inf(1), 0, 0}, mgl64.Vec3{0, 0, 0}},
		{"inf_end", mgl64.Vec3{0, 0, 0}, mgl64.Vec3{0, 0, math.Inf(-1)}},
		{"overflow_dir", mgl64.Vec3{-1e308, 0, 0}, mgl64.Vec3{1e308, 0, 0}},
		{"huge_finite", mgl64.Vec3{1e18, 0, 0}, mgl64.Vec3{1e18 + 1, 0, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			steps := 0
			TraverseBlocks(tc.start, tc.end, func(cube.Pos) bool {
				steps++
				if steps > 1000 {
					t.Fatalf("TraverseBlocks exceeded 1000 steps for %s", tc.name)
					return false
				}
				return true
			})
		})
	}
}
