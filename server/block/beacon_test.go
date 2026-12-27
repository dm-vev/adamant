package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func TestBeaconBreakDeactivateSound(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		level     int
		wantSound bool
	}{
		{name: "inactive", level: 0, wantSound: false},
		{name: "active", level: 1, wantSound: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End, Provider: world.NopProvider{}}.New()
			t.Cleanup(func() { _ = w.Close() })

			pos := cube.Pos{0, 65, 0}
			viewer := &round5SoundViewer{}
			loader := world.NewLoader(1, w, viewer)
			runWorld(w, func(tx *world.Tx) {
				loader.Move(tx, mgl64.Vec3{0, 65, 0})
				loader.Load(tx, 1)
				beacon := Beacon{level: tc.level}
				tx.SetBlock(pos, beacon, nil)
				breakBlock(beacon, pos, tx)
			})
			t.Cleanup(func() {
				runWorld(w, func(tx *world.Tx) { loader.Close(tx) })
			})

			found := false
			for _, s := range viewer.sounds {
				if c, ok := s.(sound.Custom); ok && c.Name == "block.beacon.deactivate" && c.Volume == 1 && c.Pitch == 1 {
					found = true
				}
			}
			if found != tc.wantSound {
				t.Fatalf("level=%d deactivate sound found=%v, want %v (sounds=%#v)", tc.level, found, tc.wantSound, viewer.sounds)
			}
		})
	}
}
