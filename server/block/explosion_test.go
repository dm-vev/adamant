package block

import (
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestExplosionAffectsEntityAtExactOrigin(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	record := new(exactOriginExplosionRecord)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.25, 4, 0.25}
		handle := world.EntitySpawnOpts{Position: pos}.New(exactOriginExplosionEntityType{}, exactOriginExplosionEntityConfig{record})
		tx.AddEntity(handle)
		ExplosionConfig{RandSource: rand.NewPCG(1, 2), ItemDropChance: -1}.Explode(tx, exactOriginExplosionSource{pos: pos, size: 0.1})
	})
	if record.calls != 1 || record.impact != 1 {
		t.Fatalf("exact-origin explosion calls/impact = %v/%v, want 1/1", record.calls, record.impact)
	}
}

func TestExplosionNoBlockDamagePreservesTerrainAndEntityImpact(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	record := new(exactOriginExplosionRecord)
	<-w.Exec(func(tx *world.Tx) {
		origin := mgl64.Vec3{0.5, 5.5, 0.5}
		floor := cube.Pos{0, 4, 0}
		side := cube.Pos{1, 5, 0}
		tx.SetBlock(floor, Stone{}, nil)
		tx.SetBlock(side, Glass{}, nil)
		tx.AddEntity(world.EntitySpawnOpts{Position: origin}.New(exactOriginExplosionEntityType{}, exactOriginExplosionEntityConfig{record}))
		ExplosionConfig{RandSource: rand.NewPCG(1, 2), NoBlockDamage: true, SpawnFire: true}.Explode(tx, exactOriginExplosionSource{pos: origin, size: 6})
		if _, ok := tx.Block(floor).(Stone); !ok {
			t.Fatal("non-destructive explosion removed its floor")
		}
		if _, ok := tx.Block(side).(Glass); !ok {
			t.Fatal("non-destructive explosion broke adjacent glass")
		}
		if _, ok := tx.Block(cube.PosFromVec3(origin)).(Air); !ok {
			t.Fatal("non-destructive explosion placed fire")
		}
	})
	if record.calls != 1 || record.impact != 1 {
		t.Fatalf("non-destructive explosion calls/impact = %v/%v, want 1/1", record.calls, record.impact)
	}
}

func TestExplosionThroughFireDestroysNeighbours(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		center := cube.Pos{0, 5, 0}
		bedrock := cube.Pos{0, 4, 0}
		endStone := []cube.Pos{{1, 5, 0}, {-1, 5, 0}}
		ironBars := []cube.Pos{{0, 5, 1}, {0, 5, -1}}
		obsidian := cube.Pos{0, 6, 0}

		tx.SetBlock(bedrock, Bedrock{}, nil)
		tx.SetBlock(center, Fire{}, nil)
		for _, p := range endStone {
			tx.SetBlock(p, EndStone{}, nil)
		}
		for _, p := range ironBars {
			tx.SetBlock(p, IronBars{}, nil)
		}
		tx.SetBlock(obsidian, Obsidian{}, nil)

		ExplosionConfig{RandSource: rand.NewPCG(1, 2), ItemDropChance: -1}.Explode(tx, exactOriginExplosionSource{
			pos:  center.Vec3Centre(),
			size: 6,
		})

		if _, ok := tx.Block(center).(Air); !ok {
			t.Fatalf("fire at explosion center was not cleared: got %T", tx.Block(center))
		}
		for _, p := range endStone {
			if _, ok := tx.Block(p).(Air); !ok {
				t.Fatalf("end stone at %v survived explosion through fire: got %T", p, tx.Block(p))
			}
		}
		for _, p := range ironBars {
			if _, ok := tx.Block(p).(Air); !ok {
				t.Fatalf("iron bars at %v survived explosion through fire: got %T", p, tx.Block(p))
			}
		}
		if _, ok := tx.Block(obsidian).(Obsidian); !ok {
			t.Fatalf("obsidian at %v was destroyed: got %T", obsidian, tx.Block(obsidian))
		}
		if _, ok := tx.Block(bedrock).(Bedrock); !ok {
			t.Fatalf("bedrock at %v was destroyed: got %T", bedrock, tx.Block(bedrock))
		}
	})
}

func TestExplosionThroughLightAndStructureVoid(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		block world.Block
	}{
		{name: "light", block: Light{Level: 15}},
		{name: "structure_void", block: StructureVoid{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := world.Config{Synchronous: true}.New()
			defer w.Close()
			<-w.Exec(func(tx *world.Tx) {
				center := cube.Pos{0, 5, 0}
				target := cube.Pos{1, 5, 0}
				tx.SetBlock(center, tc.block, nil)
				tx.SetBlock(target, EndStone{}, nil)
				ExplosionConfig{RandSource: rand.NewPCG(1, 2), ItemDropChance: -1}.Explode(tx, exactOriginExplosionSource{
					pos:  center.Vec3Centre(),
					size: 6,
				})
				if _, ok := tx.Block(target).(Air); !ok {
					t.Fatalf("end stone at %v survived explosion through %s: got %T", target, tc.name, tx.Block(target))
				}
			})
		})
	}
}

func TestConcurrentExplosionsLockSharedRandSource(t *testing.T) {
	t.Parallel()
	source := &concurrentExplosionSource{}
	w1 := world.Config{Synchronous: true}.New()
	w2 := world.Config{Synchronous: true}.New()
	t.Cleanup(func() {
		_ = w1.Close()
		_ = w2.Close()
	})

	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, w := range []*world.World{w1, w2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			<-w.Exec(func(tx *world.Tx) {
				ExplosionConfig{RandSource: source, ItemDropChance: -1}.Explode(tx, world.BlockExplosionSource{
					Pos: cube.Pos{}, ExplosionSize: 0.1,
				})
			})
		}()
	}
	close(start)
	wg.Wait()
	if source.overlap.Load() {
		t.Fatal("shared rand.Source was used concurrently")
	}
}

type concurrentExplosionSource struct {
	calls   atomic.Int32
	active  atomic.Int32
	overlap atomic.Bool
}

func (s *concurrentExplosionSource) Uint64() uint64 {
	if s.active.Add(1) != 1 {
		s.overlap.Store(true)
	}
	call := s.calls.Add(1)
	if call <= 2 {
		time.Sleep(20 * time.Millisecond)
	}
	s.active.Add(-1)
	return uint64(call)
}

type exactOriginExplosionSource struct {
	pos  mgl64.Vec3
	size float64
}

func (s exactOriginExplosionSource) Position() mgl64.Vec3 { return s.pos }
func (s exactOriginExplosionSource) Size() float64        { return s.size }

type exactOriginExplosionRecord struct {
	calls  int
	impact float64
}

type exactOriginExplosionEntityConfig struct{ record *exactOriginExplosionRecord }

func (c exactOriginExplosionEntityConfig) Apply(data *world.EntityData) { data.Data = c.record }

type exactOriginExplosionEntityType struct{}

func (exactOriginExplosionEntityType) Open(_ *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	return &exactOriginExplosionEntity{handle: handle, data: data}
}
func (exactOriginExplosionEntityType) EncodeEntity() string {
	return "adamant:exact_origin_explosion_test"
}
func (exactOriginExplosionEntityType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
}
func (exactOriginExplosionEntityType) DecodeNBT(map[string]any, *world.EntityData) {}
func (exactOriginExplosionEntityType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type exactOriginExplosionEntity struct {
	handle *world.EntityHandle
	data   *world.EntityData
}

func (*exactOriginExplosionEntity) Close() error             { return nil }
func (e *exactOriginExplosionEntity) H() *world.EntityHandle { return e.handle }
func (e *exactOriginExplosionEntity) Position() mgl64.Vec3   { return e.data.Pos }
func (*exactOriginExplosionEntity) Rotation() cube.Rotation  { return cube.Rotation{} }
func (e *exactOriginExplosionEntity) Explode(_ world.ExplosionSource, impact float64) {
	record := e.data.Data.(*exactOriginExplosionRecord)
	record.calls++
	record.impact = impact
}

func TestIceExplosionWithNilUser(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
		tx.SetBlock(pos, Ice{}, nil)
		ExplosionConfig{RandSource: rand.NewPCG(1, 2), ItemDropChance: 1}.Explode(tx, exactOriginExplosionSource{pos: pos.Vec3Centre(), size: 4})
	})
}

func TestExplosionRemovesBothFlowerHalvesWithOneDrop(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	w := newDropRecordingWorld(t, &dropped)

	<-w.Exec(func(tx *world.Tx) {
		base := cube.Pos{0, 64, 0}
		lower := base.Side(cube.FaceUp)
		upper := lower.Side(cube.FaceUp)
		tx.SetBlock(base, Grass{}, nil)
		tx.SetBlock(lower, DoubleFlower{Type: RoseBush(), UpperPart: false}, nil)
		tx.SetBlock(upper, DoubleFlower{Type: RoseBush(), UpperPart: true}, nil)

		blast := map[cube.Pos]struct{}{base: {}, lower: {}, upper: {}}
		tx.SetBlock(base, nil, nil)
		removeDependents(base, tx, blast)

		if _, isAir := tx.Block(lower).(Air); !isAir {
			t.Fatalf("lower half still present: %T", tx.Block(lower))
		}
		if _, isAir := tx.Block(upper).(Air); !isAir {
			t.Fatalf("upper half still present: %T", tx.Block(upper))
		}
		if len(dropped) != 1 {
			t.Fatalf("cascading removeDependents dropped %d items, want 1", len(dropped))
		}
	})
}
