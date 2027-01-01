package item_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type soundRecorderViewer struct {
	world.NopViewer
	sounds []world.Sound
}

func (v *soundRecorderViewer) ViewSound(_ mgl64.Vec3, s world.Sound) {
	v.sounds = append(v.sounds, s)
}

func (v *soundRecorderViewer) ViewSoundShared(_ mgl64.Vec3, s world.Sound, _ *world.Broadcast) {
	v.sounds = append(v.sounds, s)
}

type captureStructureGenerator struct {
	world.NopGenerator
	gotTag string
}

func (g *captureStructureGenerator) FindNearestMapFeature(structureTag string, _ cube.Pos, _ int, _ func(world.StructureLocation) bool) (world.StructureLocation, bool, error) {
	g.gotTag = structureTag
	return world.StructureLocation{
		ID:       "minecraft:stronghold",
		Position: cube.Pos{128, 32, -64},
	}, true, nil
}

func TestEnderEyeUsePassesStrongholdTagPrefix(t *testing.T) {
	t.Parallel()
	gen := &captureStructureGenerator{}
	w := world.Config{
		Dim:             world.Overworld,
		Generator:       gen,
		Entities:        entity.DefaultRegistry,
		Synchronous:     true,
		RandomTickSpeed: -1,
	}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		recorder := &soundRecorderViewer{}
		loader := world.NewLoader(1, w, recorder)
		loader.Move(tx, mgl64.Vec3{0, 64, 0})
		loader.Load(tx, 9)

		ctx := &item.UseContext{}
		user := &mapUser{pos: mgl64.Vec3{0, 64, 0}}
		if !(item.EnderEye{}).Use(tx, user, ctx) {
			t.Fatal("EnderEye.Use returned false")
		}
		if gen.gotTag != "#minecraft:eye_of_ender_located" {
			t.Fatalf("EnderEye.Use queried %q, want %q", gen.gotTag, "#minecraft:eye_of_ender_located")
		}
		if ctx.CountSub != 1 {
			t.Fatalf("EnderEye.Use consumed %d items, want 1", ctx.CountSub)
		}
		want := sound.Custom{Name: "entity.ender_eye.launch", Volume: 0.5, Pitch: 0.4}
		if len(recorder.sounds) != 1 || recorder.sounds[0] != want {
			t.Fatalf("EnderEye.Use sounds = %#v, want [%#v]", recorder.sounds, want)
		}
	})
}

func TestEnderPearlUseSound(t *testing.T) {
	t.Parallel()
	w := world.Config{
		Dim:             world.Overworld,
		Entities:        entity.DefaultRegistry,
		Synchronous:     true,
		RandomTickSpeed: -1,
	}.New()
	t.Cleanup(func() { _ = w.Close() })

	<-w.Exec(func(tx *world.Tx) {
		recorder := &soundRecorderViewer{}
		loader := world.NewLoader(1, w, recorder)
		loader.Move(tx, mgl64.Vec3{0, 64, 0})
		loader.Load(tx, 9)

		ctx := &item.UseContext{}
		user := &mapUser{pos: mgl64.Vec3{0, 64, 0}}
		if !(item.EnderPearl{}).Use(tx, user, ctx) {
			t.Fatal("EnderPearl.Use returned false")
		}
		want := sound.Custom{Name: "entity.ender_pearl.throw", Volume: 0.5, Pitch: 0.4}
		if len(recorder.sounds) != 1 || recorder.sounds[0] != want {
			t.Fatalf("EnderPearl.Use sounds = %#v, want [%#v]", recorder.sounds, want)
		}
	})
}
