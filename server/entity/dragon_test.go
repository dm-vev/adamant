package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestEnderDragonPartBoxes(t *testing.T) {
	t.Parallel()
	data := world.EntityData{Pos: mgl64.Vec3{10, 20, 30}, Data: enderDragonBehaviourConfig{Phase: dragonHovering}.New()}
	dragon := &enderDragon{Ent: &Ent{data: &data}}
	parts := dragon.PartBoxes()
	want := [8]string{"head", "neck", "body", "tail1", "tail2", "tail3", "wing1", "wing2"}
	for i, part := range parts {
		if part.Name != want[i] {
			t.Fatalf("part %d = %q, want %q", i, part.Name, want[i])
		}
		min, max := part.Box.Min(), part.Box.Max()
		center := min.Add(max).Mul(.5)
		if got, ok := dragon.PartAt(center); !ok || got != part.Name {
			t.Fatalf("PartAt(%v) = %q, %v; want %q, true", center, got, ok, part.Name)
		}
	}
}

func TestDragonNearestPlayerRange(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		pos := mgl64.Vec3{0, 80, 0}
		d := tx.AddEntity(NewEnderDragon(world.EntitySpawnOpts{Position: pos})).(*enderDragon)
		// Rank from a different point, but enforce the range from the dragon.
		origin := pos.Add(mgl64.Vec3{50, 0, 0})
		for _, tc := range []struct {
			kind            world.EntityType
			distance, limit float64
			want            bool
		}{
			{pushPlayerStubType{}, 20, 20, true},
			{pushPlayerStubType{}, 20.01, 20, false},
			{dragonInvisiblePlayerType{}, 2, 20, true},
			{dragonInvisiblePlayerType{}, 2.01, 20, false},
			{dragonInvisiblePlayerType{}, 2, 1, true},
			{dragonInvisiblePlayerType{}, 48, 20, false},
			{dragonInvisiblePlayerType{}, 48, 0, true},
		} {
			opts := world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{tc.distance, 0, 0})}
			p := tx.AddEntity(opts.New(tc.kind, pushStubConfig{state: &pushStubState{mode: world.GameModeSurvival}}))
			got := dragonNearestPlayer(tx, d.Ent, origin, tc.limit, false, nil)
			if (got == p) != tc.want {
				t.Errorf("%T at %g, range %g: selected = %v, want %v", p, tc.distance, tc.limit, got == p, tc.want)
			}
			tx.RemoveEntity(p)
		}
	})
}

func TestDragonFightBossBarUpdates(t *testing.T) {
	w := world.Config{Synchronous: true, Dim: world.End, Entities: DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		f := tx.DragonFight().(*dragonFight)
		d := f.createDragon(tx)
		viewer := tx.AddEntity(world.EntitySpawnOpts{Position: d.Position()}.New(fakeBossBarType{}, fakeBossBarConfig{})).(*fakeBossBarViewer)
		f.updatePlayers(tx)
		id := f.bar.ID()
		check := func(name string, health float64, sent int) {
			t.Helper()
			f.UpdateDragon(tx, d)
			if f.bar.ID() != id || f.bar.Text().Legacy() != name || f.bar.HealthPercentage() != health || viewer.sent != sent {
				t.Fatalf("got %q at %g after %d sends, want %q at %g after %d sends with the original ID",
					f.bar.Text().Legacy(), f.bar.HealthPercentage(), viewer.sent, name, health, sent)
			}
		}
		check("Ender Dragon", 1, 1)
		d.SetNameTag("§5Dragon")
		check("§5Dragon", 1, 2)
		check("§5Dragon", 1, 2)
		d.behaviour().health.AddHealth(-100)
		check("§5Dragon", .5, 3)
		d.SetNameTag("§aDragon")
		check("§aDragon", .5, 4)
		d.SetNameTag("")
		check("§aDragon", .5, 4)
	})
}
