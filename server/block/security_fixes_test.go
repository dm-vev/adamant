package block

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestShulkerBoxNestedNBTFilteredBeforeDecode(t *testing.T) {
	cur := map[string]any{"Name": "minecraft:shulker_box", "Count": uint8(1), "Slot": uint8(0)}
	for range 128 {
		cur = map[string]any{
			"Name":  "minecraft:shulker_box",
			"Count": uint8(1),
			"Slot":  uint8(0),
			"tag":   map[string]any{"Items": []any{cur}},
		}
	}
	sb := NewShulkerBox().DecodeNBT(map[string]any{"Items": []any{cur}}).(ShulkerBox)
	if !sb.Inventory(nil, cube.Pos{}).Empty() {
		t.Fatal("nested shulker box should have been filtered out")
	}
}

func TestFortuneBinomialCapped(t *testing.T) {
	got := fortuneBinomial(100_000)
	if got < 0 || got > maxFortuneBinomialAttempts {
		t.Fatalf("fortuneBinomial(100000) = %d, want <= %d", got, maxFortuneBinomialAttempts)
	}
}

func TestExplosionNaNAndSizeCap(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		ExplosionConfig{}.Explode(tx, exactOriginExplosionSource{
			pos:  mgl64.Vec3{math.NaN(), 64, 0},
			size: 4,
		})
		ExplosionConfig{}.Explode(tx, exactOriginExplosionSource{
			pos:  mgl64.Vec3{0, 64, 0},
			size: math.Inf(1),
		})
	})
}

func TestTrialAndPistonNBTBounds(t *testing.T) {
	if _, ok := trialNumber(math.NaN()); ok {
		t.Fatal("trialNumber accepted NaN")
	}
	if _, ok := trialNumber(math.Inf(1)); ok {
		t.Fatal("trialNumber accepted +Inf")
	}
	if _, ok := trialVec3([]any{float64(1e12), float64(0), float64(0)}); ok {
		t.Fatal("trialVec3 accepted out-of-world coordinate")
	}

	hugeIDs := make([]int64, 5000)
	for i := range hugeIDs {
		hugeIDs[i] = int64(i)
	}
	if got := readUniqueIDs(hugeIDs, 64); len(got) != 64 {
		t.Fatalf("readUniqueIDs len = %d, want 64", len(got))
	}

	hugeCoords := make([]int32, 3000)
	if got := decodePistonAttachedBlocks(map[string]any{"AttachedBlocks": hugeCoords}); len(got) != pistonMoveLimit {
		t.Fatalf("decodePistonAttachedBlocks len = %d, want %d", len(got), pistonMoveLimit)
	}
}

func TestCommandBlockChainStopsAtUnloadedChunk(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{15, 64, 0}
		cb := CommandBlock{Mode: CommandBlockImpulse, Facing: cube.FaceEast, NeedsRedstone: false}
		tx.SetBlock(pos, cb, nil)
		cb.execute(pos, tx)
		if tx.ChunkLoaded(world.ChunkPos{1, 0}) {
			t.Fatal("command block chain loaded adjacent unloaded chunk (1, 0)")
		}
	})
}

func TestMobSpawnerResetDelayOverflowAndXPExtremeRange(t *testing.T) {
	spawner := NewMobSpawner()
	spawner.minDelay = 1
	spawner.maxDelay = math.MaxInt32
	for range 16 {
		spawner.resetDelay()
		if got := spawner.delay.Load(); got < 1 {
			t.Fatalf("resetDelay produced %d < 1", got)
		}
	}
	r := XPDropRange{math.MinInt, math.MaxInt}
	_ = r.RandomValue()
	if got := (XPDropRange{5, 5}).RandomValue(); got != 5 {
		t.Fatalf("XPDropRange{5,5} = %d, want 5", got)
	}
}

func TestMobSpawnerCanSpawnAtUnloadedChunk(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		spawner := NewMobSpawner()
		far := mgl64.Vec3{8000.5, 64, 8000.5}
		if spawner.canSpawnAt(tx, far) {
			t.Fatal("canSpawnAt returned true for unloaded chunk")
		}
		if tx.ChunkLoaded(world.ChunkPos{500, 500}) {
			t.Fatal("canSpawnAt synchronously loaded unloaded chunk (500, 500)")
		}
	})
}
