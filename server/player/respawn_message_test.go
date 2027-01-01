package player

import (
	"io"
	"log/slog"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func newRespawnTestDimensions(t *testing.T) (overworld, nether *world.World) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dims := map[world.Dimension]*world.World{}
	owConf := world.Config{
		Log:         log,
		Synchronous: true,
		PortalDestination: func(dim world.Dimension) *world.World {
			return dims[dim]
		},
	}
	owConf.DefaultWorld = func() *world.World { return overworld }
	overworld = owConf.New()
	overworld.SetSpawn(cube.Pos{10, 64, 10})
	dims[world.Overworld] = overworld

	nether = world.Config{
		Log:         log,
		Dim:         world.Nether,
		Synchronous: true,
		PortalDestination: func(dim world.Dimension) *world.World {
			return dims[dim]
		},
		DefaultWorld: func() *world.World { return overworld },
	}.New()
	dims[world.Nether] = nether
	t.Cleanup(func() {
		_ = nether.Close()
		_ = overworld.Close()
	})
	return overworld, nether
}

func TestNetherDeathWithoutAnchorHasNoInvalidRespawnMessage(t *testing.T) {
	_, nether := newRespawnTestDimensions(t)
	r := clienttest.New()
	handle := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}, ID: uuid.New()}.New(Type, Config{
		Client: r, Position: mgl64.Vec3{0.5, 64, 0.5}, GameMode: world.GameModeSurvival,
	})
	<-nether.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(handle).(*Player)
		_, _, broken, _, worldSpawn, _ := p.spawnLocation()
		if broken || !worldSpawn {
			t.Fatalf("spawnLocation() broken=%v worldSpawn=%v, want false, true", broken, worldSpawn)
		}
		p.addHealth(-p.MaxHealth())
		r.Reset()
		p.respawn(nil)
		for _, call := range r.CallsTo("SendMessage") {
			if got := argText(t, call, 0); text.Equal(got, chat.MessageRespawnAnchorNotValid.F().Text(p.Locale())) {
				t.Fatalf("unexpected MessageRespawnAnchorNotValid when dying in Nether without anchor: %q", got.Legacy())
			}
		}
	})
}

func TestNetherDeathWithBrokenAnchorSendsRespawnAnchorNotValid(t *testing.T) {
	_, nether := newRespawnTestDimensions(t)
	r := clienttest.New()
	anchorPos := cube.Pos{4, 64, 4}
	id := uuid.New()
	handle := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}, ID: id}.New(Type, Config{
		Client: r, Position: mgl64.Vec3{0.5, 64, 0.5}, UUID: id, GameMode: world.GameModeSurvival,
		RespawnDimension: world.Nether, RespawnPosition: anchorPos, HasRespawnPoint: true,
	})
	<-nether.Exec(func(tx *world.Tx) {
		tx.SetBlock(anchorPos, block.RespawnAnchor{Charge: 0}, nil)
		p := tx.AddEntity(handle).(*Player)
		_, _, broken, dim, worldSpawn, _ := p.spawnLocation()
		if !broken || dim != world.Nether || !worldSpawn {
			t.Fatalf("spawnLocation() broken=%v dim=%v worldSpawn=%v, want true, Nether, true", broken, dim, worldSpawn)
		}
		p.addHealth(-p.MaxHealth())
		r.Reset()
		p.respawn(nil)
		want := chat.MessageRespawnAnchorNotValid.F().Text(p.Locale())
		found := false
		for _, call := range r.CallsTo("SendMessage") {
			if text.Equal(argText(t, call, 0), want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected MessageRespawnAnchorNotValid for depleted Nether anchor, calls=%v", r.CallsTo("SendMessage"))
		}
	})
}

func TestOverworldDeathWithoutBedHasNoInvalidRespawnMessage(t *testing.T) {
	overworld, _ := newRespawnTestDimensions(t)
	r := clienttest.New()
	handle := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}, ID: uuid.New()}.New(Type, Config{
		Client: r, Position: mgl64.Vec3{0.5, 64, 0.5}, GameMode: world.GameModeSurvival,
	})
	<-overworld.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(handle).(*Player)
		_, _, broken, _, worldSpawn, _ := p.spawnLocation()
		if broken || !worldSpawn {
			t.Fatalf("spawnLocation() broken=%v worldSpawn=%v, want false, true", broken, worldSpawn)
		}
		p.addHealth(-p.MaxHealth())
		r.Reset()
		p.respawn(nil)
		for _, call := range r.CallsTo("SendMessage") {
			if got := argText(t, call, 0); text.Equal(got, chat.MessageBedNotValid.F().Text(p.Locale())) {
				t.Fatalf("unexpected MessageBedNotValid when dying in Overworld without bed: %q", got.Legacy())
			}
		}
	})
}

func TestNetherDeathWithUnreachableOverworldBedReportsBedNotAnchor(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	overworld := world.Config{Log: log, Synchronous: true}.New()
	overworld.SetSpawn(cube.Pos{10, 64, 10})
	nether := world.Config{
		Log:          log,
		Dim:          world.Nether,
		Synchronous:  true,
		DefaultWorld: func() *world.World { return overworld },
	}.New()
	t.Cleanup(func() {
		_ = nether.Close()
		_ = overworld.Close()
	})

	r := clienttest.New()
	id := uuid.New()
	handle := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}, ID: id}.New(Type, Config{
		Client: r, Position: mgl64.Vec3{0.5, 64, 0.5}, UUID: id, GameMode: world.GameModeSurvival,
		RespawnDimension: world.Overworld, RespawnPosition: cube.Pos{2, 64, 2}, HasRespawnPoint: true,
	})
	<-nether.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(handle).(*Player)
		_, _, broken, dim, _, _ := p.spawnLocation()
		if !broken || dim != world.Overworld {
			t.Fatalf("spawnLocation() broken=%v dim=%v, want true, Overworld", broken, dim)
		}
	})
}
