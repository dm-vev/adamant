package mcdb

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

func TestRandomTickSpeedPersistsAcrossMCDBReopen(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	w := world.Config{Provider: db, Synchronous: true, RandomTickSpeed: -1}.New()
	if err := w.SetGameRule("random_tick_speed", 7); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	w = world.Config{Provider: db, Synchronous: true, RandomTickSpeed: -1}.New()
	got, ok := w.GameRule("random_tick_speed")
	if !ok || got != 7 {
		t.Fatalf("reopened random_tick_speed = (%v, %t), want (7, true)", got, ok)
	}
	if err := w.SetGameRule("random_tick_speed", 0); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	w = world.Config{Provider: db, Synchronous: true, RandomTickSpeed: 3}.New()
	t.Cleanup(func() { _ = w.Close() })
	got, ok = w.GameRule("random_tick_speed")
	if !ok || got != 0 {
		t.Fatalf("reopened disabled random_tick_speed = (%v, %t), want (0, true)", got, ok)
	}
}

func TestMapDataToNBTAndDragonFightTypedNilMaps(t *testing.T) {
	var nilMap map[string]any
	root := map[string]any{}
	data := world.MapData{
		ID:             -1,
		CanonicalID:    1,
		HasCanonicalID: true,
		NativeColors:   make([]byte, 128*128*4),
		Decorations: []world.MapDecoration{{
			NativeNBT: map[string]any{"data": nilMap, "key": nilMap},
		}},
	}
	if err := mapDataToNBT(root, data); err != nil {
		t.Fatalf("mapDataToNBT returned error: %v", err)
	}

	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.lmu.Lock()
	db.endFight = map[string]any{"data": nilMap}
	db.lmu.Unlock()
	if err := db.SaveDragonFightData(world.DragonFightData{}); err != nil {
		t.Fatalf("SaveDragonFightData failed on typed-nil data compound: %v", err)
	}
}
