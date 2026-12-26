package cube

import (
	"math"
	"testing"
)

func TestOrientationFromYawAndRotationOrientationRange(t *testing.T) {
	t.Parallel()
	yaws := []float64{
		math.NaN(),
		math.Inf(1),
		math.Inf(-1),
		-720, -360, -359, -180, -90, -22.5, -1, -0.01,
		0, 0.01, 1, 22.5, 90, 180, 337.5, 348.75, 359, 359.99, 360, 720,
	}
	for _, yaw := range yaws {
		o := OrientationFromYaw(yaw)
		if o < 0 || o > 15 {
			t.Fatalf("OrientationFromYaw(%v) = %d, want [0, 15]", yaw, o)
		}
		ro := (Rotation{yaw, 0}).Orientation()
		if ro < 0 || ro > 15 {
			t.Fatalf("Rotation{%v, 0}.Orientation() = %d, want [0, 15]", yaw, ro)
		}
		if ro != o {
			t.Fatalf("Rotation{%v, 0}.Orientation() = %d, want OrientationFromYaw = %d", yaw, ro, o)
		}
	}
	if got := OrientationFromYaw(math.NaN()); got != 0 {
		t.Fatalf("OrientationFromYaw(NaN) = %d, want 0", got)
	}
	if got := OrientationFromYaw(math.Inf(1)); got != 0 {
		t.Fatalf("OrientationFromYaw(+Inf) = %d, want 0", got)
	}
	if got := OrientationFromYaw(359.9); got != 0 {
		t.Fatalf("OrientationFromYaw(359.9) = %d, want 0", got)
	}
}
