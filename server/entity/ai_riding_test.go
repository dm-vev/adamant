package entity

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestAIRidingCamelSeats(t *testing.T) {
	for _, tc := range []struct {
		name     string
		newMount func(world.EntitySpawnOpts) *world.EntityHandle
	}{{"camel", NewCamel}, {"camel_husk", NewCamelHusk}} {
		t.Run(tc.name, func(t *testing.T) {
			w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
			defer w.Close()
			mustDo(t, w, func(tx *world.Tx) {
				opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
				vehicle := tx.AddEntity(tc.newMount(opts))
				mount := mountFromEntity(vehicle)
				front := tx.AddEntity(NewHusk(opts)).(*Husk)
				rear := tx.AddEntity(NewParched(opts)).(*Parched)
				if !mobStartRiding(tx, front, vehicle, false) || !mobStartRiding(tx, rear, vehicle, false) {
					t.Fatal("could not seat both riders")
				}
				// AI may hold the common mount or the concrete species.
				for _, v := range []world.Entity{vehicle, mount} {
					if first, ok := firstPassenger(tx, v); !ok || first.H() != front.H() {
						t.Fatalf("%T did not select the front passenger", v)
					}
				}
				mount.Dismount(tx, front)
				if rear.Riding() != vehicle.H() || front.Riding() != nil {
					t.Fatal("dismounting the front passenger changed the wrong riding link")
				}
				for _, v := range []world.Entity{vehicle, mount} {
					if first, ok := firstPassenger(tx, v); ok || first != nil {
						t.Errorf("%T promoted the rear passenger into an empty steering seat", v)
					}
				}
			})
		})
	}
}

func TestAIRidingCamelHuskLinks(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		viewer := &entityEventViewer{}
		loader := world.NewLoader(2, w, viewer)
		defer loader.Close(tx)
		loader.Move(tx, opts.Position)
		loader.Load(tx, 9)

		camel := tx.AddEntity(NewCamelHusk(opts)).(*CamelHusk)
		front := tx.AddEntity(NewHusk(opts)).(*Husk)
		rear := tx.AddEntity(NewParched(opts)).(*Parched)
		if !mobStartRiding(tx, front, camel, false) || !mobStartRiding(tx, rear, camel, false) {
			t.Fatal("could not seat both riders")
		}
		front.state().ridingLinkPending = true
		rear.state().ridingLinkPending = true
		for range 2 {
			front.state().tickRidingLink(front.Ent, tx)
			rear.state().tickRidingLink(rear.Ent, tx)
		}
		want := []entityLinkEvent{
			{vehicle: camel.H(), rider: front.H(), linkType: LinkRider, on: true},
			{vehicle: camel.H(), rider: rear.H(), linkType: LinkPassenger, on: true},
		}
		if !slices.Equal(viewer.links, want) {
			t.Errorf("expected one delayed link per seat, got %+v", viewer.links)
		}
	})
}

func TestAIRidingPiglinStack(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		hoglin := tx.AddEntity(NewHoglin(opts))
		// The fourth baby shares the third baby's target. An adult always
		// mounts the hoglin directly, even when it already carries a stack.
		stack := []world.Entity{hoglin}
		for i, tc := range []struct {
			baby   bool
			target int
		}{{true, 0}, {true, 1}, {true, 2}, {true, 2}, {false, 0}} {
			rider := tx.AddEntity(opts.New(piglinType{}, piglinConfig{baby: tc.baby})).(*Piglin)
			if !mobStartRiding(tx, rider, hoglin, false) || rider.Riding() != stack[tc.target].H() {
				t.Fatalf("piglin %d did not ride stack level %d", i+1, tc.target)
			}
			stack = append(stack, rider)
		}
		// Targeting a piglin directly must not climb the rest of its stack.
		baby := tx.AddEntity(opts.New(piglinType{}, piglinConfig{baby: true})).(*Piglin)
		if !mobStartRiding(tx, baby, stack[1], false) || baby.Riding() != stack[1].H() {
			t.Fatal("baby piglin climbed a stack on a non-hoglin target")
		}
	})
}
