package block

import (
	"math/rand/v2"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type decayEntityType struct{ id string }

func (t decayEntityType) Open(_ *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return decayEntity{h: h}
}
func (t decayEntityType) EncodeEntity() string                      { return t.id }
func (decayEntityType) BBox(world.Entity) cube.BBox                 { return cube.BBox{} }
func (decayEntityType) DecodeNBT(map[string]any, *world.EntityData) {}
func (decayEntityType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (decayEntityConfig) Apply(*world.EntityData)                   {}
func (e decayEntity) H() *world.EntityHandle                        { return e.h }
func (decayEntity) Position() mgl64.Vec3                            { return mgl64.Vec3{} }
func (decayEntity) Rotation() cube.Rotation                         { return cube.Rotation{} }
func (decayEntity) Close() error                                    { return nil }

type decayEntityConfig struct{}
type decayEntity struct{ h *world.EntityHandle }

func TestExplosionDropDecayFollowsSourceGamerule(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	source := func(id string) world.ExplosionSource {
		h := world.EntitySpawnOpts{}.New(decayEntityType{id}, decayEntityConfig{})
		return world.EntityExplosionSource{Entity: decayEntity{h: h}}
	}
	cases := []struct {
		name string
		src  world.ExplosionSource
		rule string
		def  bool
	}{
		{"tnt", source("minecraft:tnt"), "tnt_explosion_drop_decay", false},
		{"tnt minecart", source("minecraft:tnt_minecart"), "tnt_explosion_drop_decay", false},
		{"end crystal", source("minecraft:ender_crystal"), "block_explosion_drop_decay", true},
		{"creeper", source("minecraft:creeper"), "mob_explosion_drop_decay", true},
		{"bed", world.BlockExplosionSource{}, "block_explosion_drop_decay", true},
	}
	for _, c := range cases {
		if got := explosionDropDecay(w, c.src); got != c.def {
			t.Errorf("%s: default decay %v, want %v", c.name, got, c.def)
		}
		if err := w.SetGameRule(c.rule, !c.def); err != nil {
			t.Fatal(err)
		}
		if got := explosionDropDecay(w, c.src); got != !c.def {
			t.Errorf("%s: decay with %s=%v is %v", c.name, c.rule, !c.def, got)
		}
		if err := w.SetGameRule(c.rule, c.def); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExplosionExemptsShulkerBoxAndLecternBookFromDecay(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	w := newDropRecordingWorld(t, &dropped)
	<-w.Exec(func(tx *world.Tx) {
		sPos, lPos := cube.Pos{0, 64, 1}, cube.Pos{0, 64, -1}
		s := NewShulkerBox()
		_ = s.inventory.SetItem(0, item.NewStack(item.Diamond{}, 3))
		tx.SetBlock(sPos, s, nil)
		tx.SetBlock(lPos, Lectern{Book: item.NewStack(item.WrittenBook{Title: "Keep"}, 1)}, nil)
		ExplosionConfig{
			ItemDropChance: 0.0001,
			RandSource:     rand.NewPCG(1, 2),
		}.Explode(tx, world.BlockExplosionSource{Pos: cube.Pos{0, 64, 0}, ExplosionSize: 4})
	})
	var gotShulker, gotBook bool
	for _, st := range dropped {
		if sb, ok := st.Item().(ShulkerBox); ok {
			if inside, _ := sb.inventory.Item(0); inside.Count() == 3 {
				gotShulker = true
			}
		}
		if wb, ok := st.Item().(item.WrittenBook); ok && wb.Title == "Keep" {
			gotBook = true
		}
	}
	if !gotShulker || !gotBook {
		t.Fatalf("explosion drops missing exempt items: shulker=%v book=%v", gotShulker, gotBook)
	}
}
