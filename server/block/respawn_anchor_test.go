package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type spawnMapProvider struct {
	world.NopProvider
	spawns map[uuid.UUID]cube.Pos
}

func (p *spawnMapProvider) LoadPlayerSpawnPosition(id uuid.UUID) (cube.Pos, bool, error) {
	pos, ok := p.spawns[id]
	return pos, ok, nil
}

func (p *spawnMapProvider) SavePlayerSpawnPosition(id uuid.UUID, pos cube.Pos) error {
	p.spawns[id] = pos
	return nil
}

type respawnAnchorSoundRecorder struct {
	world.NopViewer
	sounds []sound.Custom
}

func (r *respawnAnchorSoundRecorder) ViewSound(_ mgl64.Vec3, s world.Sound) {
	if c, ok := s.(sound.Custom); ok {
		r.sounds = append(r.sounds, c)
	}
}

func TestRespawnAnchorSetSpawnEmitsSound(t *testing.T) {
	t.Parallel()
	provider := &spawnMapProvider{spawns: make(map[uuid.UUID]cube.Pos)}
	w := world.Config{Dim: world.Nether, Provider: provider, Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := cube.Pos{5, 64, 5}
	rec := &respawnAnchorSoundRecorder{}
	<-w.Exec(func(tx *world.Tx) {
		l := world.NewLoader(1, w, rec)
		l.Move(tx, pos.Vec3())
		l.Load(tx, 9)
		tx.SetBlock(pos, RespawnAnchor{Charge: 1}, nil)

		u := &testSleeper{}
		if !tx.Block(pos).(RespawnAnchor).Activate(pos, cube.FaceUp, tx, u, &item.UseContext{}) {
			t.Fatal("RespawnAnchor.Activate in Nether returned false")
		}
		if len(rec.sounds) != 1 || rec.sounds[0].Name != "block.respawn_anchor.set_spawn" || rec.sounds[0].Volume != 1 || rec.sounds[0].Pitch != 1 {
			t.Fatalf("got sounds %+v, want single block.respawn_anchor.set_spawn (1, 1)", rec.sounds)
		}

		// Activating the same anchor again with spawn already set should not re-emit.
		if !tx.Block(pos).(RespawnAnchor).Activate(pos, cube.FaceUp, tx, u, &item.UseContext{}) {
			t.Fatal("second RespawnAnchor.Activate in Nether returned false")
		}
		if len(rec.sounds) != 1 {
			t.Fatalf("got %d sounds after re-activating same anchor, want 1", len(rec.sounds))
		}
	})
}
