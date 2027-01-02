package anticheat

import (
	"math"
	"strings"
	"testing"
)

func TestConfigRejectsNonFiniteThresholds(t *testing.T) {
	for _, tc := range []struct {
		key string
		set func(*UserConfig, float64)
	}{
		{"Speed.ActAt", func(c *UserConfig, v float64) { c.Speed.ActAt = v }},
		{"Speed.KickAt", func(c *UserConfig, v float64) { c.Speed.KickAt = v }},
		{"Speed.Decay", func(c *UserConfig, v float64) { c.Speed.Decay = v }},
		{"EntityReach.Creative", func(c *UserConfig, v float64) { c.EntityReach.Creative = v }},
		{"Ascend.GroundDepth", func(c *UserConfig, v float64) { c.Ascend.GroundDepth = v }},
		{"AttackAim.MinCos", func(c *UserConfig, v float64) { c.AttackAim.MinCos = v }},
		{"BreakTime.Tolerance", func(c *UserConfig, v float64) { c.BreakTime.Tolerance = v }},
	} {
		for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			uc := DefaultUserConfig()
			uc.Enabled = false
			tc.set(&uc, value)
			if c, err := uc.Config(nil); c != nil || err == nil || !strings.HasPrefix(err.Error(), "AntiCheat."+tc.key+" ") {
				t.Errorf("%s = %v returned %v, want a validation error naming the key", tc.key, value, err)
			}
		}
	}
}

func TestConfigThresholdBoundaries(t *testing.T) {
	uc := DefaultUserConfig()
	uc.LogInterval, uc.MaxLatencyTicks, uc.Grace = 0, 0, Grace{}
	uc.FastUse.MinTicks, uc.Timer.Tolerance, uc.Timer.MaxBalance = 0, 0, 0
	for _, v := range []float64{-1, 1} {
		uc.AttackAim.MinCos = v
		uc.BreakTime.Tolerance = 1
		c, err := uc.Config(nil)
		if err != nil {
			t.Fatal(err)
		}
		if c.AttackAim.MinCos != v || c.BreakTime.Tolerance != 1 || c.Grace != (Grace{}) ||
			c.LogInterval != 0 || c.MaxLatencyTicks != 0 || c.FastUse.MinTicks != 0 || c.Timer.Tolerance != 0 || c.Timer.MaxBalance != 0 {
			t.Error("valid endpoint or explicit zero replaced by a default")
		}
	}
	uc.AttackAim.MinCos = math.Nextafter(-1, -2)
	uc.BreakTime.Tolerance = math.Nextafter(1, 2)
	if _, err := uc.Config(nil); err == nil || !strings.HasPrefix(err.Error(), "AntiCheat.BreakTime.Tolerance ") || strings.Contains(err.Error(), "MinCos") {
		t.Errorf("two invalid settings returned %v, want only the first invalid key", err)
	}
	uc.BreakTime.Tolerance = math.SmallestNonzeroFloat64
	if _, err := uc.Config(nil); err == nil || !strings.HasPrefix(err.Error(), "AntiCheat.AttackAim.MinCos ") {
		t.Errorf("cosine below -1 returned %v, want a MinCos error", err)
	}
}

func TestConfigTickCountBounds(t *testing.T) {
	const limit = min(math.MaxInt32, math.MaxInt/8)
	for _, tc := range []struct {
		key     string
		minimum int
		set     func(*UserConfig, int)
	}{
		{"LogInterval", 0, func(c *UserConfig, n int) { c.LogInterval = n }},
		{"MaxLatencyTicks", 0, func(c *UserConfig, n int) { c.MaxLatencyTicks = n }},
		{"Grace.Dismount", 0, func(c *UserConfig, n int) { c.Grace.Dismount = n }},
		{"Grace.GameMode", 0, func(c *UserConfig, n int) { c.Grace.GameMode = n }},
		{"Grace.Impulse", 0, func(c *UserConfig, n int) { c.Grace.Impulse = n }},
		{"Grace.Join", 0, func(c *UserConfig, n int) { c.Grace.Join = n }},
		{"Grace.Respawn", 0, func(c *UserConfig, n int) { c.Grace.Respawn = n }},
		{"Grace.Teleport", 0, func(c *UserConfig, n int) { c.Grace.Teleport = n }},
		{"Grace.WorldChange", 0, func(c *UserConfig, n int) { c.Grace.WorldChange = n }},
		{"Fly.HoverTicks", 1, func(c *UserConfig, n int) { c.Fly.HoverTicks = n }},
		{"FastUse.MinTicks", 0, func(c *UserConfig, n int) { c.FastUse.MinTicks = n }},
		{"Timer.Tolerance", 0, func(c *UserConfig, n int) { c.Timer.Tolerance = n }},
		{"Timer.MaxBalance", 0, func(c *UserConfig, n int) { c.Timer.MaxBalance = n }},
		{"Timer.MaxQueue", 1, func(c *UserConfig, n int) { c.Timer.MaxQueue = n }},
	} {
		t.Run(tc.key, func(t *testing.T) {
			for _, n := range []int{math.MinInt, tc.minimum - 1, tc.minimum, limit, limit + 1, math.MaxInt} {
				uc := DefaultUserConfig()
				tc.set(&uc, n)
				c, err := uc.Config(nil)
				if n >= tc.minimum && n <= limit {
					if err != nil || c == nil {
						t.Errorf("%d should be accepted: %v", n, err)
					}
				} else if c != nil || err == nil || !strings.HasPrefix(err.Error(), "AntiCheat."+tc.key+" ") {
					t.Errorf("%d: want a validation error naming the key, got %v", n, err)
				}
			}
		})
	}
	if got := HoverLimit(limit, true); got != 8*limit {
		t.Errorf("maximum Slow Falling window = %d, want %d", got, 8*limit)
	}
}
