package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestDragonPatternOrientationOrder(t *testing.T) {
	// A pattern with several matches uses the first one. Pin the order and
	// handedness independently of cube.Faces and the cross product.
	down, up := cube.Pos{0, -1, 0}, cube.Pos{0, 1, 0}
	north, south := cube.Pos{0, 0, -1}, cube.Pos{0, 0, 1}
	west, east := cube.Pos{-1, 0, 0}, cube.Pos{1, 0, 0}
	type axes struct{ right, up, forward cube.Pos }
	want := [...]axes{
		{east, north, down}, {south, east, down}, {west, south, down}, {north, west, down},
		{west, north, up}, {north, east, up}, {east, south, up}, {south, west, up},
		{west, down, north}, {east, up, north}, {down, east, north}, {up, west, north},
		{north, down, east}, {south, up, east}, {up, north, east}, {down, south, east},
		{east, down, south}, {west, up, south}, {up, east, south}, {down, west, south},
		{south, down, west}, {north, up, west}, {down, north, west}, {up, south, west},
	}
	n := 0
	matched := forEachGolemPatternOrientation(func(right, up, forward cube.Pos) bool {
		got := axes{right, up, forward}
		if n >= len(want) || got != want[n] {
			t.Fatalf("unexpected orientation %d: %+v", n, got)
		}
		n++
		return false
	})
	if matched || n != len(want) {
		t.Errorf("visited %d orientations, matched = %t, want 24 and false", n, matched)
	}
}

func TestDragonRotatedExitPortal(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		// Build the pattern facing east with its up axis pointing south.
		origin := cube.Pos{8, 70, 8}
		for _, off := range endPortalBedrockOffsets {
			tx.SetBlock(origin.Add(cube.Pos{off[2], -off[0], -off[1]}), block.Bedrock{}, nil)
		}
		p, ok := findEndPortalPattern(tx, origin, make(map[cube.Pos]bool))
		if !ok || p.block(1, 2, 3) != (cube.Pos{11, 69, 6}) {
			t.Errorf("rotated portal match = %+v, found = %v", p, ok)
		}
	})
}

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
