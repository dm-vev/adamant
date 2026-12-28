package item_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type spawnEggTestViewer struct {
	world.NopViewer
	added     []mgl64.Vec3
	teleports []mgl64.Vec3
}

func (v *spawnEggTestViewer) ViewEntity(e world.Entity) {
	v.added = append(v.added, e.Position())
}

func (v *spawnEggTestViewer) ViewEntityTeleport(_ world.Entity, pos mgl64.Vec3) {
	v.teleports = append(v.teleports, pos)
}

type spawnEggTestType struct {
	id  string
	box cube.BBox
}

func (t spawnEggTestType) EncodeEntity() string                        { return t.id }
func (t spawnEggTestType) BBox(world.Entity) cube.BBox                 { return t.box }
func (t spawnEggTestType) DecodeNBT(map[string]any, *world.EntityData) {}
func (t spawnEggTestType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (t spawnEggTestType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &spawnEggTestEntity{tx: tx, h: h, d: d}
}

type spawnEggTestEntity struct {
	tx *world.Tx
	h  *world.EntityHandle
	d  *world.EntityData
}

func (e *spawnEggTestEntity) H() *world.EntityHandle  { return e.h }
func (e *spawnEggTestEntity) Position() mgl64.Vec3    { return e.d.Pos }
func (e *spawnEggTestEntity) Rotation() cube.Rotation { return e.d.Rot }
func (e *spawnEggTestEntity) Teleport(pos mgl64.Vec3) {
	viewers := e.tx.Viewers(e.d.Pos)
	e.d.Pos = pos
	for _, v := range viewers {
		v.ViewEntityTeleport(e, pos)
	}
	e.tx.ReleaseViewers(viewers)
}
func (e *spawnEggTestEntity) Close() error { return nil }

type spawnEggTestConfig struct{}

func (spawnEggTestConfig) Apply(*world.EntityData) {}

func TestSpawnEggSpawnsSettledWithoutTeleport(t *testing.T) {
	cowType := spawnEggTestType{id: "minecraft:cow", box: cube.Box(-0.45, 0, -0.45, 0.45, 1.4, 0.45)}
	wideType := spawnEggTestType{id: "minecraft:spider", box: cube.Box(-0.7, 0, -0.7, 0.7, 0.9, 0.7)}

	var seenOpts world.EntitySpawnOpts
	reg := world.EntityRegistryConfig{
		SpawnMob: func(id string, opts world.EntitySpawnOpts) *world.EntityHandle {
			seenOpts = opts
			if id == "minecraft:spider" {
				return opts.New(wideType, spawnEggTestConfig{})
			}
			return opts.New(cowType, spawnEggTestConfig{})
		},
	}.New([]world.EntityType{cowType, wideType})

	w := world.Config{Synchronous: true, Entities: reg}.New()
	t.Cleanup(func() { _ = w.Close() })

	viewer := &spawnEggTestViewer{}
	loader := world.NewLoader(1, w, viewer)
	t.Cleanup(func() { w.Do(func(tx *world.Tx) { loader.Close(tx) }) })
	w.Do(func(tx *world.Tx) {
		loader.Move(tx, mgl64.Vec3{0.5, 64, 0.5})
		loader.Load(tx, 1)
	})

	t.Run("solid ground emits settled ViewEntity with no teleport", func(t *testing.T) {
		viewer.added, viewer.teleports = nil, nil
		w.Do(func(tx *world.Tx) {
			tx.SetBlock(cube.Pos{0, 63, 0}, block.Stone{}, nil)
			ctx := &item.UseContext{}
			ok := (item.SpawnEgg{Entity: "minecraft:cow"}).UseOnBlock(cube.Pos{0, 63, 0}, cube.FaceUp, mgl64.Vec3{}, tx, nil, ctx)
			if !ok {
				t.Fatal("SpawnEgg.UseOnBlock returned false")
			}
		})
		want := mgl64.Vec3{0.5, 64, 0.5}
		if seenOpts.Position != want {
			t.Fatalf("SpawnMob opts.Position = %v, want %v", seenOpts.Position, want)
		}
		if len(viewer.added) != 1 || viewer.added[0] != want {
			t.Fatalf("ViewEntity positions = %v, want [%v]", viewer.added, want)
		}
		if len(viewer.teleports) != 0 {
			t.Fatalf("unexpected ViewEntityTeleport calls: %v", viewer.teleports)
		}
	})

	t.Run("wide mob collides with adjacent block column", func(t *testing.T) {
		viewer.added, viewer.teleports = nil, nil
		w.Do(func(tx *world.Tx) {
			tx.SetBlock(cube.Pos{2, 63, 0}, block.Stone{}, nil)
			tx.SetBlock(cube.Pos{3, 64, 0}, block.Stone{}, nil)
			ctx := &item.UseContext{}
			ok := (item.SpawnEgg{Entity: "minecraft:spider"}).UseOnBlock(cube.Pos{2, 63, 0}, cube.FaceUp, mgl64.Vec3{}, tx, nil, ctx)
			if !ok {
				t.Fatal("SpawnEgg.UseOnBlock returned false")
			}
		})
		want := mgl64.Vec3{2.5, 65, 0.5}
		if len(viewer.added) != 1 || viewer.added[0] != want {
			t.Fatalf("ViewEntity positions = %v, want [%v]", viewer.added, want)
		}
		if len(viewer.teleports) != 0 {
			t.Fatalf("unexpected ViewEntityTeleport calls: %v", viewer.teleports)
		}
	})

	t.Run("cow next to adjacent block column settles on ground", func(t *testing.T) {
		viewer.added, viewer.teleports = nil, nil
		w.Do(func(tx *world.Tx) {
			tx.SetBlock(cube.Pos{4, 63, 0}, block.Stone{}, nil)
			tx.SetBlock(cube.Pos{5, 64, 0}, block.Stone{}, nil)
			ctx := &item.UseContext{}
			ok := (item.SpawnEgg{Entity: "minecraft:cow"}).UseOnBlock(cube.Pos{4, 63, 0}, cube.FaceUp, mgl64.Vec3{}, tx, nil, ctx)
			if !ok {
				t.Fatal("SpawnEgg.UseOnBlock returned false")
			}
		})
		want := mgl64.Vec3{4.5, 64, 0.5}
		if seenOpts.Position != want {
			t.Fatalf("cow SpawnMob opts.Position = %v, want %v", seenOpts.Position, want)
		}
		if len(viewer.added) != 1 || viewer.added[0] != want {
			t.Fatalf("ViewEntity positions = %v, want [%v]", viewer.added, want)
		}
		if len(viewer.teleports) != 0 {
			t.Fatalf("unexpected ViewEntityTeleport calls: %v", viewer.teleports)
		}
	})
}

type spawnEggStrictBBoxType struct {
	id string
}

func (t spawnEggStrictBBoxType) EncodeEntity() string { return t.id }
func (spawnEggStrictBBoxType) BBox(e world.Entity) cube.BBox {
	// Deliberately performs an unchecked type assertion like area_effect_cloud and player.
	ent := e.(*spawnEggTestEntity)
	half := ent.d.Data.(float64)
	return cube.Box(-half, 0, -half, half, 1.0, half)
}
func (spawnEggStrictBBoxType) DecodeNBT(map[string]any, *world.EntityData) {}
func (spawnEggStrictBBoxType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (spawnEggStrictBBoxType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &spawnEggTestEntity{tx: tx, h: h, d: d}
}

type spawnEggHalfWidthConfig struct{ half float64 }

func (c spawnEggHalfWidthConfig) Apply(d *world.EntityData) { d.Data = c.half }

func TestSpawnEggUsesInstanceBBoxWithoutNilPanic(t *testing.T) {
	strictType := spawnEggStrictBBoxType{id: "minecraft:slime"}
	nextHalf := 0.7
	reg := world.EntityRegistryConfig{
		SpawnMob: func(id string, opts world.EntitySpawnOpts) *world.EntityHandle {
			return opts.New(strictType, spawnEggHalfWidthConfig{half: nextHalf})
		},
	}.New([]world.EntityType{strictType})

	w := world.Config{Synchronous: true, Entities: reg}.New()
	t.Cleanup(func() { _ = w.Close() })

	viewer := &spawnEggTestViewer{}
	loader := world.NewLoader(1, w, viewer)
	t.Cleanup(func() { w.Do(func(tx *world.Tx) { loader.Close(tx) }) })
	w.Do(func(tx *world.Tx) {
		loader.Move(tx, mgl64.Vec3{0.5, 64, 0.5})
		loader.Load(tx, 1)
		tx.SetBlock(cube.Pos{0, 63, 0}, block.Stone{}, nil)
		tx.SetBlock(cube.Pos{1, 64, 0}, block.Stone{}, nil)
	})

	t.Run("large instance collides with adjacent column", func(t *testing.T) {
		nextHalf = 0.7
		viewer.added, viewer.teleports = nil, nil
		w.Do(func(tx *world.Tx) {
			if !(item.SpawnEgg{Entity: "minecraft:slime"}).UseOnBlock(cube.Pos{0, 63, 0}, cube.FaceUp, mgl64.Vec3{}, tx, nil, &item.UseContext{}) {
				t.Fatal("SpawnEgg.UseOnBlock returned false")
			}
		})
		want := mgl64.Vec3{0.5, 65, 0.5}
		if len(viewer.added) != 1 || viewer.added[0] != want {
			t.Fatalf("ViewEntity positions = %v, want [%v]", viewer.added, want)
		}
		if len(viewer.teleports) != 0 {
			t.Fatalf("unexpected ViewEntityTeleport calls: %v", viewer.teleports)
		}
	})

	t.Run("baby instance settles on ground past adjacent column", func(t *testing.T) {
		nextHalf = 0.2
		viewer.added, viewer.teleports = nil, nil
		w.Do(func(tx *world.Tx) {
			if !(item.SpawnEgg{Entity: "minecraft:slime"}).UseOnBlock(cube.Pos{0, 63, 0}, cube.FaceUp, mgl64.Vec3{}, tx, nil, &item.UseContext{}) {
				t.Fatal("SpawnEgg.UseOnBlock returned false")
			}
		})
		want := mgl64.Vec3{0.5, 64, 0.5}
		if len(viewer.added) != 1 || viewer.added[0] != want {
			t.Fatalf("ViewEntity positions = %v, want [%v]", viewer.added, want)
		}
		if len(viewer.teleports) != 0 {
			t.Fatalf("unexpected ViewEntityTeleport calls: %v", viewer.teleports)
		}
	})
}
