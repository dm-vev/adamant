package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type blockSoundRecorder struct {
	world.NopViewer
	sounds []world.Sound
}

func (v *blockSoundRecorder) ViewSound(_ mgl64.Vec3, s world.Sound) {
	v.sounds = append(v.sounds, s)
}

type burningTestEntity struct {
	world.Entity
	onFire int64
}

func (e *burningTestEntity) OnFireDuration() int64 { return e.onFire }

func TestWaterloggedCampfire(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		ground := cube.Pos{0, 64, 0}
		pos := ground.Side(cube.FaceUp)
		tx.SetBlock(ground, Stone{}, nil)
		tx.SetBlock(pos, Water{Depth: 8, Still: true}, nil)

		c := Campfire{Type: NormalFire()}
		u := &placementTestUser{tx: tx}
		if !c.UseOnBlock(ground, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("waterlogged campfire placement failed")
		}
		placed, ok := tx.Block(pos).(Campfire)
		if !ok || !placed.Extinguished {
			t.Fatalf("waterlogged campfire placed as %#v, want Extinguished=true", tx.Block(pos))
		}

		// A burning entity stepping in a waterlogged campfire must not re-ignite it.
		placed.EntityInside(pos, tx, &burningTestEntity{onFire: 100})
		after, ok := tx.Block(pos).(Campfire)
		if !ok || !after.Extinguished {
			t.Fatalf("waterlogged campfire after burning entity = %#v, want Extinguished=true", tx.Block(pos))
		}
	})
}

func TestCampfirePlaysSoundOnlyOnIgnition(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	viewer := &blockSoundRecorder{}
	loader := world.NewLoader(2, w, viewer)
	<-w.Exec(func(tx *world.Tx) {
		defer loader.Close(tx)
		pos := cube.Pos{0, 65, 0}
		loader.Move(tx, pos.Vec3())
		loader.Load(tx, 100)

		// An already lit campfire stays silent.
		lit := Campfire{Type: NormalFire(), Extinguished: false}
		tx.SetBlock(pos, lit, nil)
		if lit.Ignite(pos, tx, nil) {
			t.Fatal("Ignite on lit campfire returned true")
		}
		if len(viewer.sounds) != 0 {
			t.Fatalf("Ignite on lit campfire played sounds: %#v", viewer.sounds)
		}

		// A waterlogged campfire stays silent.
		unlit := Campfire{Type: NormalFire(), Extinguished: true}
		tx.SetBlock(pos, Water{Depth: 8, Still: true}, nil)
		tx.SetBlock(pos, unlit, nil)
		if unlit.Ignite(pos, tx, nil) {
			t.Fatal("Ignite on waterlogged campfire returned true")
		}
		if len(viewer.sounds) != 0 {
			t.Fatalf("Ignite on waterlogged campfire played sounds: %#v", viewer.sounds)
		}

		// Only a successful ignition plays a sound.
		tx.SetLiquid(pos, nil)
		tx.SetBlock(pos, nil, &world.SetOpts{DisableBlockUpdates: true})
		tx.SetBlock(pos, unlit, nil)
		if !unlit.Ignite(pos, tx, nil) {
			t.Fatal("Ignite on dry extinguished campfire returned false")
		}
		if len(viewer.sounds) != 1 {
			t.Fatalf("Ignite on dry campfire played %d sounds, want 1", len(viewer.sounds))
		}
		if _, ok := viewer.sounds[0].(sound.Ignite); !ok {
			t.Fatalf("Ignite sound = %T, want sound.Ignite", viewer.sounds[0])
		}
	})
}
