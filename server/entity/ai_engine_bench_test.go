package entity

import (
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
)

func TestAIEngineBrainMemoryTTLNBTRoundTrip(t *testing.T) {
	// An axolotl carries the remaining hunting cooldown in its bucket NBT.
	before := &axolotlBehaviour{br: newAxolotlBrain()}
	before.br.setWithExpiry(memHasHuntingCooldown, true, 3)
	before.br.tickExpiringMemories()
	tag := make(map[string]any)
	before.saveBucket(tag)
	raw, err := nbt.Marshal(tag)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := nbt.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded["HuntingCooldown"]; got != int64(2) {
		t.Fatalf("saved cooldown = %v (%T), want int64(2)", got, got)
	}

	after := &axolotlBehaviour{br: newAxolotlBrain()}
	after.loadBucket(decoded)
	// Zero is still present until the next expiry pass.
	for want := int64(2); want >= 0; want-- {
		value, ok := after.br.get(memHasHuntingCooldown)
		if got := after.br.timeUntilExpiry(memHasHuntingCooldown); !ok || value != true || got != want {
			t.Fatalf("restored cooldown = (%v, %d), want (true, %d)", value, got, want)
		}
		after.br.tickExpiringMemories()
	}
	if after.br.has(memHasHuntingCooldown) {
		t.Fatal("restored cooldown survived the expiry pass at zero")
	}
	saved := make(map[string]any)
	after.saveBucket(saved)
	if _, ok := saved["HuntingCooldown"]; ok {
		t.Fatal("expired cooldown persisted in bucket NBT")
	}
}

func TestAIEnginePathCacheChunkVersions(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		col := world.ChunkPos{-1, 0}
		tx.SetBlock(cube.Pos{-14, 63, 4}, block.Stone{}, nil)
		version, ok := tx.ColumnBlockVersion(col)
		if !ok {
			t.Fatal("missing tracked chunk")
		}
		key := sharedPathKey{start: cube.Pos{-14, 64, 4}, target: cube.Pos{-6, 64, 4}}
		var end *pathNodeData
		for i := range 9 {
			end = &pathNodeData{x: key.start[0] + i, y: 64, z: 4, g: float32(i), cameFrom: end}
		}
		path := reconstructMobPath(end, key.target, true)
		cache := ensureSharedPathCache(tx)
		cache.store(key, path, []world.ChunkPos{col}, []uint64{version})

		// A write to an untracked column must leave this path usable.
		tx.SetBlock(cube.Pos{40, 64, 4}, block.Stone{}, nil)
		if got, hit := cache.lookup(tx.NewReadView(), key); !hit || !pathsIdentical(got, path) {
			t.Fatal("unrelated chunk change affected the cached path")
		}
		// Even an off-route change in the tracked column must invalidate it.
		tx.SetBlock(cube.Pos{-12, 64, 10}, block.Stone{}, nil)
		next, ok := tx.ColumnBlockVersion(col)
		if !ok || next == version {
			t.Fatal("tracked chunk version did not change")
		}
		if got, hit := cache.lookup(tx.NewReadView(), key); hit || got != nil {
			t.Fatal("read view returned a stale path")
		}
		cache.store(key, path, []world.ChunkPos{col}, []uint64{next})
		if got, hit := cache.lookup(tx, key); !hit || !pathsIdentical(got, path) {
			t.Fatal("path stored with the new chunk version was not reusable")
		}
	})
}
