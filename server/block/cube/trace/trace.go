package trace

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/go-gl/mathgl/mgl64"
	"math"
)

const maxTraverseSteps = 4096

func nonFiniteVec3(v mgl64.Vec3) bool {
	return math.IsNaN(v[0]) || math.IsInf(v[0], 0) ||
		math.IsNaN(v[1]) || math.IsInf(v[1], 0) ||
		math.IsNaN(v[2]) || math.IsInf(v[2], 0)
}

// TraverseBlocks performs a ray trace between the start and end coordinates.
// A function 'f' is passed which is called for each voxel; if f returns false, traversal stops.
// If start and end are the same, f is invoked once for the start position.
func TraverseBlocks(start, end mgl64.Vec3, f func(pos cube.Pos) (con bool)) {
	if nonFiniteVec3(start) || nonFiniteVec3(end) {
		return
	}
	dir := end.Sub(start)
	if nonFiniteVec3(dir) {
		return
	}
	if mgl64.FloatEqual(dir.LenSqr(), 0) {
		f(cube.PosFromVec3(start))
		return
	}
	dir = dir.Normalize()
	if nonFiniteVec3(dir) {
		return
	}

	b := cube.PosFromVec3(start)

	step := signVec3(dir)
	stepX, stepY, stepZ := int(step[0]), int(step[1]), int(step[2])
	max := boundaryVec3(start, dir)

	delta := safeDivideVec3(step, dir)

	r := start.Sub(end).Len()
	if math.IsNaN(r) || math.IsInf(r, 0) {
		return
	}
	for steps := 0; steps < maxTraverseSteps; steps++ {
		if !f(b) {
			return
		}

		switch {
		case max[0] < max[1] && max[0] < max[2]:
			if max[0] > r {
				return
			}
			b[0] += stepX
			next := max[0] + delta[0]
			if !(next > max[0]) {
				return
			}
			max[0] = next
		case max[1] < max[2]:
			if max[1] > r {
				return
			}
			b[1] += stepY
			next := max[1] + delta[1]
			if !(next > max[1]) {
				return
			}
			max[1] = next
		default:
			if max[2] > r {
				return
			}
			b[2] += stepZ
			next := max[2] + delta[2]
			if !(next > max[2]) {
				return
			}
			max[2] = next
		}
	}
}

// safeDivideVec3 ...
func safeDivideVec3(dividend, divisor mgl64.Vec3) mgl64.Vec3 {
	return mgl64.Vec3{
		safeDivide(dividend[0], divisor[0]),
		safeDivide(dividend[1], divisor[1]),
		safeDivide(dividend[2], divisor[2]),
	}
}

// safeDivide divides the dividend by the divisor, but if the divisor is 0, it returns 0.
func safeDivide(dividend, divisor float64) float64 {
	if divisor == 0.0 {
		return 0.0
	}
	return dividend / divisor
}

// boundaryVec3 ...
func boundaryVec3(v1, v2 mgl64.Vec3) mgl64.Vec3 {
	return mgl64.Vec3{boundary(v1[0], v2[0]), boundary(v1[1], v2[1]), boundary(v1[2], v2[2])}
}

// boundary returns the distance that must be travelled on an axis from the start point with the direction vector
// component to cross a block boundary.
func boundary(start, dir float64) float64 {
	if dir == 0.0 {
		return math.Inf(1)
	}

	if dir < 0.0 {
		start, dir = -start, -dir
		if math.Floor(start) == start {
			return 0.0
		}
	}

	return (1 - (start - math.Floor(start))) / dir
}

// signVec3 ...
func signVec3(v1 mgl64.Vec3) mgl64.Vec3 {
	return mgl64.Vec3{sign(v1[0]), sign(v1[1]), sign(v1[2])}
}

// sign ...
func sign(f float64) float64 {
	switch {
	case f > 0.0:
		return 1.0
	case f < 0.0:
		return -1.0
	}
	return 0.0
}
