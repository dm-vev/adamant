package entity_test

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestFireworkZeroDurationNeverBecomesImmortal(t *testing.T) {
	t.Parallel()
	// Regression: plain item.Firework{} has Duration == 0; previously 1 in 42
	// rockets rolled RandomisedDuration() == 0, which passiveBehaviourConfig.New
	// turned into math.MaxInt64 (292 years), leaving permanent elytra boosts.
	for range 1000 {
		d := (item.Firework{}).RandomisedDuration()
		if d < time.Second/2 || d > time.Second/2+11*(time.Second/20) {
			t.Fatalf("default Firework.RandomisedDuration() = %v, want in [500ms, 1050ms]", d)
		}
	}

	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()

	var (
		ownerH  *world.EntityHandle
		rockets []*world.EntityHandle
	)
	<-w.Exec(func(tx *world.Tx) {
		owner := tx.AddEntity(entity.NewPig(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}))
		ownerH = owner.H()
		for range 300 {
			h := tx.AddEntity(entity.NewFireworkAttached(world.EntitySpawnOpts{Position: owner.Position()}, item.Firework{}, owner)).H()
			rockets = append(rockets, h)
		}
	})

	// Advance 30 ticks (1.5s): every default flight-1 rocket (10..21 ticks + 1 close tick) must expire.
	for step := range 30 {
		<-w.Exec(func(tx *world.Tx) {
			if owner, ok := ownerH.Entity(tx); ok {
				if mover, ok := owner.(interface {
					Move(mgl64.Vec3, float64, float64)
				}); ok {
					mover.Move(mgl64.Vec3{1.5, 0, 0}, 0, 0)
				}
			}
		})
		w.AdvanceTick()
		_ = step
	}

	alive := 0
	<-w.Exec(func(tx *world.Tx) {
		for _, h := range rockets {
			if _, ok := h.Entity(tx); ok {
				alive++
			}
		}
	})
	if alive != 0 {
		t.Fatalf("%d of %d attached default fireworks remained alive after 30 ticks, want 0", alive, len(rockets))
	}
}
