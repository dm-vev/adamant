package model

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
)

func TestPortalBBox(t *testing.T) {
	t.Parallel()
	bx := (Portal{Axis: cube.X}).BBox(cube.Pos{}, nil)
	if len(bx) != 1 || bx[0].Min() != (mgl64.Vec3{0, 0, 0.375}) || bx[0].Max() != (mgl64.Vec3{1, 1, 0.625}) {
		t.Fatalf("Portal{X}.BBox() = %v, want [0,0,0.375]-[1,1,0.625]", bx)
	}
	bz := (Portal{Axis: cube.Z}).BBox(cube.Pos{}, nil)
	if len(bz) != 1 || bz[0].Min() != (mgl64.Vec3{0.375, 0, 0}) || bz[0].Max() != (mgl64.Vec3{0.625, 1, 1}) {
		t.Fatalf("Portal{Z}.BBox() = %v, want [0.375,0,0]-[0.625,1,1]", bz)
	}
}
