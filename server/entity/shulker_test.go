package entity

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/mcdb"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func TestNewFromCanonicalNBTBuildsWorldlessShulkerAndPreservesState(t *testing.T) {
	t.Parallel()
	position := mgl64.Vec3{12.5, 70, -9.25}
	rotation := cube.Rotation{135, -10}
	handle, err := NewFromStructureNBT(map[string]any{
		"id":         "minecraft:shulker",
		"AttachFace": "east",
		"Peek":       int8(73),
		"Color":      int8(5),
		"Health":     float32(18),
	}, world.EntitySpawnOpts{Position: position, Rotation: rotation})
	if err != nil {
		t.Fatal(err)
	}
	if handle.World() != nil || handle.Type() != entityShulkerType {
		t.Fatalf("expected a worldless shulker handle, got world=%v type=%v", handle.World(), handle.Type().EncodeEntity())
	}
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer w.Close()
	var nbt map[string]any
	<-w.Exec(func(tx *world.Tx) {
		shulker := tx.AddEntity(handle).(*Shulker)
		if shulker.Position() != position || shulker.Rotation() != rotation {
			t.Fatalf("spawn transform = %v/%v, want %v/%v", shulker.Position(), shulker.Rotation(), position, rotation)
		}
		// Java lime (5) is Bedrock variant 10.
		if shulker.Health() != 18 || shulker.AttachFace() != cube.FaceEast || shulker.Peek() != 73 || shulker.Color() != 10 {
			t.Fatalf("decoded shulker state = health %v, face %v, peek %v, color %v", shulker.Health(), shulker.AttachFace(), shulker.Peek(), shulker.Color())
		}
		nbt = entityShulkerType.EncodeNBT(shulker.data)
	})
	health, ok := nativeMobAttribute(nbt, "minecraft:health")
	if !ok || health.Current != 18 || health.Base != 30 {
		t.Fatalf("native shulker health attribute = %#v, want current 18/base 30", health)
	}
	variant, ok := nativeMobVariant(nbt)
	if !ok || variant != 10 {
		t.Fatalf("native shulker variant = %d, want 10", variant)
	}
	if extra := readNativeMobExtraState(nbt); extra["Color"] != byte(5) {
		t.Fatalf("Java shulker colour = %v, want 5", extra["Color"])
	}
}

func TestNewFromCanonicalNBTRejectsUnknownEntity(t *testing.T) {
	t.Parallel()
	if _, err := NewFromStructureNBT(map[string]any{"id": "minecraft:unknown_template_mob"}, world.EntitySpawnOpts{}); err == nil {
		t.Fatal("expected an unknown Java entity id to fail rather than create a placeholder")
	}
}

func TestShulkerSurvivesMCDBRestart(t *testing.T) {
	t.Parallel()
	coloured, err := NewFromStructureNBT(map[string]any{
		"id": "minecraft:shulker", "AttachFace": "east",
		"Peek": int8(73), "Color": int8(5), "Health": float32(18),
		"FutureSourceData": map[string]any{
			"Flag": int8(-1), "Bytes": []int8{-128, -1, 0, 127},
			"Records": []any{map[string]any{"Flag": int8(-128)}},
		},
	}, world.EntitySpawnOpts{Position: mgl64.Vec3{10.5, 70, 8.5}})
	if err != nil {
		t.Fatal(err)
	}
	natural := NewShulker(world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 70, 8.5}}, ShulkerBehaviourConfig{})
	cases := []struct {
		handle       *world.EntityHandle
		face         cube.Face
		peek, colour uint8
		health       float64
	}{
		{natural, cube.FaceDown, 0, 16, 30},
		{coloured, cube.FaceEast, 73, 10, 18},
	}
	path := t.TempDir()
	open := func() *world.World {
		db, err := mcdb.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return world.Config{Synchronous: true, Provider: db, Generator: world.NopGenerator{}, Entities: DefaultRegistry, RandomTickSpeed: -1}.New()
	}
	w := open()
	t.Cleanup(func() {
		if w != nil {
			_ = w.Close()
		}
	})
	<-w.Exec(func(tx *world.Tx) {
		for _, tc := range cases {
			tx.AddEntity(tc.handle)
		}
	})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w = nil
	w = open()
	found := make([]bool, len(cases))
	<-w.Exec(func(tx *world.Tx) {
		tx.Block(cube.Pos{8, 70, 8})
		for e := range tx.Entities() {
			for i, tc := range cases {
				if e.H().UUID() != tc.handle.UUID() {
					continue
				}
				shulker, ok := e.(*Shulker)
				if !ok {
					t.Errorf("restored actor = %T", e)
					continue
				}
				found[i] = true
				if shulker.AttachFace() != tc.face || shulker.Peek() != tc.peek || shulker.Color() != tc.colour || shulker.Health() != tc.health {
					t.Errorf("restored shulker %d: face=%v peek=%d colour=%d health=%v", i, shulker.AttachFace(), shulker.Peek(), shulker.Color(), shulker.Health())
				}
			}
		}
	})
	for i, restored := range found {
		if !restored {
			t.Errorf("shulker %d disappeared after MCDB restart", i)
		}
	}
}

func TestShulkerBulletHitAppliesLevitation(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		owner := tx.AddEntity(NewShulker(world.EntitySpawnOpts{
			Position: mgl64.Vec3{6.5, 70, 8.5},
		}, ShulkerBehaviourConfig{Peek: 100})).(*Shulker)
		target := tx.AddEntity(NewShulker(world.EntitySpawnOpts{
			Position: mgl64.Vec3{12.5, 70, 8.5},
		}, ShulkerBehaviourConfig{Peek: 100})).(*Shulker)
		handle := NewShulkerBullet(world.EntitySpawnOpts{
			Position: owner.Position().Add(mgl64.Vec3{0, .5, 0}),
			Velocity: mgl64.Vec3{.15, 0, 0},
		}, owner.H(), target.H())
		bullet := tx.AddEntity(handle).(*shulkerBullet)
		for tick := range 40 {
			if _, loaded := handle.Entity(tx); !loaded {
				break
			}
			bullet.Tick(tx, int64(tick))
		}
		if owner.Health() != 30 || len(owner.Effects()) != 0 {
			t.Errorf("bullet hit its launcher: health=%v effects=%v", owner.Health(), owner.Effects())
		}
		if target.Health() != 26 {
			t.Errorf("health after bullet hit = %v, want 26", target.Health())
		}
		effects := target.Effects()
		if len(effects) != 1 || effects[0].Type() != effect.Levitation ||
			effects[0].Level() != 1 || effects[0].Duration() != 10*time.Second {
			t.Fatalf("effects after bullet hit = %v, want Levitation I for 10 seconds", effects)
		}
		if _, loaded := handle.Entity(tx); loaded {
			t.Error("bullet remained in world after its hit")
		}
	})
}

func TestShulkerNativeVariantOverridesGenericColor(t *testing.T) {
	t.Parallel()
	for _, variant := range []int32{0, 15, 16} {
		var data world.EntityData
		entityShulkerType.DecodeNBT(map[string]any{
			"Variant": variant,
			"Color":   byte(5),
		}, &data)
		shulker := entityShulkerType.Open(nil, nil, &data).(*Shulker)
		if got := shulker.Color(); got != uint8(variant) {
			t.Errorf("native Variant %d with generic Color 5 decoded shell colour %d", variant, got)
		}
	}
}

func TestShulkerBulletCanHitOwnerAfterLeaving(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		owner := tx.AddEntity(NewShulker(world.EntitySpawnOpts{
			Position: mgl64.Vec3{8.5, 70, 8.5},
		}, ShulkerBehaviourConfig{Peek: 100})).(*Shulker)
		handle := NewShulkerBullet(world.EntitySpawnOpts{
			Position: mgl64.Vec3{12.5, 70.5, 8.5},
			Velocity: mgl64.Vec3{.15, 0, 0},
		}, owner.H(), nil)
		bullet := tx.AddEntity(handle).(*shulkerBullet)
		bullet.Tick(tx, 0)
		bullet.SetVelocity(mgl64.Vec3{-1, 0, 0})
		for tick := range 4 {
			bullet.Tick(tx, int64(tick+1))
		}
		if owner.Health() != 26 {
			t.Fatalf("returning bullet left launcher health %v, want 26", owner.Health())
		}
		effects := owner.Effects()
		if len(effects) != 1 || effects[0].Type() != effect.Levitation || effects[0].Level() != 1 {
			t.Fatalf("effects after returning bullet hit = %v, want Levitation I", effects)
		}
		bullet.Tick(tx, 5)
		if _, loaded := handle.Entity(tx); loaded {
			t.Error("returning bullet remained in world after its hit")
		}
	})
}

type shulkerTestViewer struct {
	world.NopViewer
	sounds []string
	states []struct {
		face cube.Face
		peek uint8
	}
}

func (v *shulkerTestViewer) ViewSound(_ mgl64.Vec3, s world.Sound) {
	if c, ok := s.(sound.Custom); ok {
		v.sounds = append(v.sounds, c.Name)
	}
}

func (v *shulkerTestViewer) ViewEntityState(e world.Entity) {
	if s, ok := e.(*Shulker); ok {
		v.states = append(v.states, struct {
			face cube.Face
			peek uint8
		}{face: s.AttachFace(), peek: s.Peek()})
	}
}

func TestShulkerOpenOnWallDoesNotSuffocate(t *testing.T) {
	t.Parallel()
	faces := []cube.Face{cube.FaceDown, cube.FaceUp, cube.FaceNorth, cube.FaceSouth, cube.FaceWest, cube.FaceEast}
	for _, face := range faces {
		t.Run(face.String(), func(t *testing.T) {
			t.Parallel()
			w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
			defer w.Close()
			<-w.Exec(func(tx *world.Tx) {
				pos := cube.Pos{8, 70, 8}
				tx.SetBlock(pos.Side(face), block.Stone{}, nil)
				shulker := tx.AddEntity(NewShulker(world.EntitySpawnOpts{
					Position: pos.Vec3Middle(),
				}, ShulkerBehaviourConfig{
					AttachFace: face,
					Peek:       100,
				})).(*Shulker)
				for tick := range 40 {
					shulker.Tick(tx, int64(tick))
				}
				if shulker.Health() != 30 {
					t.Fatalf("open shulker on %s suffocated: health=%v, want 30", face, shulker.Health())
				}
				if shulker.AttachFace() != face {
					t.Fatalf("open shulker moved off %s to %s", face, shulker.AttachFace())
				}
				m := shulker.behaviour().ai.Mob(shulker.Ent, shulker)
				if mobInWall(m) {
					t.Fatalf("mobInWall returned true for open shulker on %s", face)
				}
			})
		})
	}
}

func TestShulkerSetRawPeekNoDuplicateCloseSound(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	viewer := &shulkerTestViewer{}
	<-w.Exec(func(tx *world.Tx) {
		loader := world.NewLoader(2, w, viewer)
		loader.Move(tx, mgl64.Vec3{8.5, 70, 8.5})
		loader.Load(tx, 9)
		shulker := tx.AddEntity(NewShulker(world.EntitySpawnOpts{
			Position: mgl64.Vec3{8.5, 70, 8.5},
		}, ShulkerBehaviourConfig{Peek: 100})).(*Shulker)
		b := shulker.behaviour()
		m := b.ai.Mob(shulker.Ent, shulker)
		b.setRawPeek(m, 0)
		b.setRawPeek(m, 0)
		if len(viewer.sounds) != 1 || viewer.sounds[0] != "entity.shulker.close" {
			t.Fatalf("sounds after closing twice = %v, want [entity.shulker.close]", viewer.sounds)
		}
		b.setRawPeek(m, 100)
		b.setRawPeek(m, 100)
		if len(viewer.sounds) != 2 || viewer.sounds[1] != "entity.shulker.open" {
			t.Fatalf("sounds after opening twice = %v, want [entity.shulker.close entity.shulker.open]", viewer.sounds)
		}
	})
}

func TestShulkerTeleportBroadcastsState(t *testing.T) {
	t.Parallel()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	viewer := &shulkerTestViewer{}
	<-w.Exec(func(tx *world.Tx) {
		loader := world.NewLoader(2, w, viewer)
		loader.Move(tx, mgl64.Vec3{8.5, 70, 8.5})
		loader.Load(tx, 9)
		// Build a sturdy stone floor so any horizontal teleport spot in range
		// is valid with FaceDown.
		for x := 0; x <= 16; x++ {
			for z := 0; z <= 16; z++ {
				tx.SetBlock(cube.Pos{x, 69, z}, block.Stone{}, nil)
			}
		}
		shulker := tx.AddEntity(NewShulker(world.EntitySpawnOpts{
			Position: mgl64.Vec3{8.5, 70, 8.5},
		}, ShulkerBehaviourConfig{Peek: 100})).(*Shulker)
		shulker.Tick(tx, 0)
		viewer.states = nil
		b := shulker.behaviour()
		m := b.ai.Mob(shulker.Ent, shulker)
		teleported := false
		for range 50 {
			if b.teleportSomewhere(m) {
				teleported = true
				break
			}
		}
		if !teleported {
			t.Fatal("shulker failed to teleport onto sturdy floor")
		}
		if shulker.Peek() != 0 {
			t.Fatalf("peek after teleport = %d, want 0", shulker.Peek())
		}
		if len(viewer.states) == 0 {
			t.Fatal("teleportSomewhere did not broadcast entity state to viewers")
		}
		last := viewer.states[len(viewer.states)-1]
		if last.face != shulker.AttachFace() || last.peek != 0 {
			t.Fatalf("broadcast state = %+v, want face=%v peek=0", last, shulker.AttachFace())
		}
	})
}
