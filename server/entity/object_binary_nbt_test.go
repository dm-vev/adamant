package entity

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// reloadObject compares wire tags regenerated from live state alone. Retained
// tags must neither hide a lost field nor be edited while saving or loading.
func reloadObject(t *testing.T, typ world.EntityType, src world.EntityData) any {
	t.Helper()
	wire := binaryNBT(t, typ.EncodeNBT(&src))
	original := world.CloneNativeEntityNBT(wire)
	dst := world.EntityData{Pos: src.Pos, NativeNBT: world.CloneNativeEntityNBT(wire)}
	typ.DecodeNBT(wire, &dst)
	typ.EncodeNBT(&dst)
	if !reflect.DeepEqual(wire, original) || !reflect.DeepEqual(dst.NativeNBT, original) {
		t.Error("load or save changed input or retained NBT")
	}
	dst.NativeNBT = nil
	if got := binaryNBT(t, typ.EncodeNBT(&dst)); !reflect.DeepEqual(got, original) {
		t.Error("re-encoded wire tags differ")
	}
	return dst.Data
}

func TestObjectBinaryNBTItem(t *testing.T) {
	stack := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).Damage(232).WithCustomName("Loot").WithLore("one", "two")
	for _, delay := range []time.Duration{0, 750 * time.Millisecond, 32767 * time.Second / 20} {
		t.Run(delay.String(), func(t *testing.T) {
			src := itemBehaviourConfig{Item: stack}.New()
			src.pickupDelay = delay
			got := reloadObject(t, ItemType, world.EntityData{Data: src}).(*ItemBehaviour)
			if !got.Item().Equal(stack) || got.pickupDelay != delay {
				t.Errorf("item equal = %v, pickup delay = %v, want %v", got.Item().Equal(stack), got.pickupDelay, delay)
			}
		})
	}
}

func TestObjectBinaryNBTPickupDelay(t *testing.T) {
	stack := item.NewStack(item.Diamond{}, 1)
	for _, tc := range []struct {
		name  string
		ticks any
		want  time.Duration
	}{
		{"missing", nil, time.Second / 2},
		{"negative_long", int64(-1), time.Second / 2},
		{"negative_short", int16(-1), time.Second / 2},
		{"zero_short", int16(0), 0},
		{"zero_int", int32(0), 0},
		{"zero_long", int64(0), 0},
		{"one_second", int16(20), time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tags := map[string]any{"Item": item.WriteNBT(stack)}
			if tc.ticks != nil {
				tags["PickupDelay"] = tc.ticks
			}
			var data world.EntityData
			ItemType.DecodeNBT(binaryNBT(t, tags), &data)
			if got := data.Data.(*ItemBehaviour).pickupDelay; got != tc.want {
				t.Errorf("pickup delay = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestObjectBinaryNBTTNT(t *testing.T) {
	owner := uuid.MustParse("fe321022-bf09-44ed-8f6e-987654321abc")
	for _, ticks := range []int64{0, 411, 40000} {
		want := tntConfig{fuse: time.Duration(ticks) * time.Second / 20, owner: owner, nativeOwnerID: 1<<40 + 7}
		t.Run(want.fuse.String(), func(t *testing.T) {
			var data world.EntityData
			want.Apply(&data)
			got := reloadObject(t, tNTType, data).(*tntBehaviour)
			if got.owner != owner || got.nativeOwnerID != want.nativeOwnerID || got.Fuse() != want.fuse {
				t.Errorf("owner = %v, native ID = %d, fuse = %v, want %v", got.owner, got.nativeOwnerID, got.Fuse(), want.fuse)
			}
		})
	}
}

func TestObjectBinaryNBTCloud(t *testing.T) {
	conf := AreaEffectCloudBehaviourConfig{
		Potion: potion.Swiftness(), Particle: CloudParticleDragonBreath,
		Radius: 2.5, RadiusUseGrowth: -.5, RadiusTickGrowth: -.03125,
		Duration: 15 * time.Second, DurationUseGrowth: -750 * time.Millisecond,
		WaitTime: 0, ReapplicationDelay: time.Second, DurationScale: .25,
		Effects: []effect.Effect{
			effect.NewInfinite(effect.JumpBoost, 2),
			effect.NewAmbient(effect.Resistance, 1, 4*time.Second).WithoutParticles(),
			effect.NewInstant(effect.InstantDamage, 2),
		},
	}
	src := conf.New()
	src.SetRadius(1.75)
	got := reloadObject(t, entityAreaEffectCloudType, world.EntityData{Data: src}).(*AreaEffectCloudBehaviour)
	if got.conf.DurationUseGrowth != conf.DurationUseGrowth {
		t.Errorf("duration change = %v, want %v", got.conf.DurationUseGrowth, conf.DurationUseGrowth)
	}
	if !slices.Equal(got.Effects(), src.Effects()) {
		t.Errorf("effects = %v, want %v", got.Effects(), src.Effects())
	}
	if got.Radius() != src.Radius() || got.duration != src.duration || got.Particle() != src.Particle() || got.conf.WaitTime != 0 {
		t.Error("lost radius, duration, particle or explicit zero wait time")
	}
}

func TestObjectBinaryNBTInstantCloudParticles(t *testing.T) {
	for _, hidden := range []bool{true, false} {
		entry := map[string]any{"Id": byte(7), "Amplifier": byte(1)}
		if hidden {
			entry["ShowParticles"] = byte(0)
		}
		got, ok := decodeCloudEffect(binaryNBT(t, entry))
		if !ok || got.Type() != effect.InstantDamage || got.Level() != 2 || got.ParticlesHidden() != hidden {
			t.Errorf("instant damage with ShowParticles=%v decoded as %+v (ok=%v)", entry["ShowParticles"], got, ok)
		}
	}
}

func TestObjectBinaryNBTArmourStand(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	main := item.NewStack(item.Sword{Tier: item.ToolTierStone}, 1).Damage(12).WithCustomName("Stone")
	off := item.NewStack(block.Sand{Red: true}, 3).WithLore("first", "second")
	src := armourStandBehaviourConfig{PoseIndex: 12, MainHand: main, OffHand: off}.New()
	tier := item.ArmourTierIron{}
	src.Armour().SetHelmet(item.NewStack(item.Helmet{Tier: tier}, 1).Damage(17))
	src.Armour().SetBoots(item.NewStack(item.Boots{Tier: tier}, 1).WithCustomName("Boots"))
	got := reloadObject(t, entityArmourStandType, world.EntityData{Data: src}).(*armourStandBehaviour)
	m, o := got.HeldItems()
	if !main.Equal(m) || !off.Equal(o) || got.PoseIndex() != 12 ||
		!got.Armour().Helmet().Equal(src.Armour().Helmet()) || !got.Armour().Boots().Equal(src.Armour().Boots()) {
		t.Error("lost equipment or pose")
	}
}

func TestObjectBinaryNBTFallingBlock(t *testing.T) {
	world.DefaultBlockRegistry.Finalize()
	src := fallingBlockBehaviourConfig{Block: block.Sand{Red: true}, DistanceFallen: 19.125}.New()
	src.HurtEntities(2.5, 40)
	got := reloadObject(t, FallingBlockType, world.EntityData{Data: src}).(*FallingBlockBehaviour)
	if got.Block() != src.Block() || got.passive.fallDistance != 19.125 || !got.hurts || got.hurtPerBlock != 2.5 || got.hurtMax != 40 {
		t.Error("lost block variant, distance or damage")
	}
}

func TestObjectBinaryNBTPainting(t *testing.T) {
	for _, facing := range bedrockPaintingDirection {
		pos := cube.Pos{-40001, 67, 203}
		motive := PaintingMotive{Name: "backyard", Width: 3, Height: 4}
		box := paintingBox(pos, facing, motive)
		data := world.EntityData{Pos: box.Min().Add(box.Max()).Mul(.5)}
		paintingConfig{motive: motive, facing: facing, pos: pos}.Apply(&data)
		got := reloadObject(t, entityPaintingType, data).(*paintingBehaviour)
		if got.pos != pos || got.facing != facing || got.motive != motive {
			t.Errorf("painting facing %v restored as %+v", facing, got)
		}
	}
}

func TestObjectBinaryNBTValues(t *testing.T) {
	for _, tc := range []struct {
		typ  world.EntityType
		conf world.EntityConfig
	}{
		{ExperienceOrbType, experienceOrbBehaviourConfig{Experience: 70002}},
		{entityLeashKnotType, leashKnotConfig{Pos: cube.Pos{-40001, -17, 80002}}},
		{entityEvokerFangsType, &evokerFangsBehaviour{warmup: 137}},
		{entityOminousItemSpawnerType, ominousItemSpawnerConfig{Item: item.NewStack(item.Diamond{}, 12).WithLore("loot"), Delay: 1<<38 + 29}},
		{EndCrystalType, EndCrystalBehaviourConfig{ExplosionSize: 9.5, PermanentlyInvulnerable: true, BeamTarget: &mgl64.Vec3{-40001, 59, 70002}}},
	} {
		t.Run(tc.typ.EncodeEntity(), func(t *testing.T) {
			var data world.EntityData
			tc.conf.Apply(&data)
			reloadObject(t, tc.typ, data)
		})
	}
}

func TestObjectBinaryNBTStationary(t *testing.T) {
	// These types rely on the common actor tags, including NameTag for text.
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	defer w.Close()
	for _, h := range []*world.EntityHandle{NewText("label", mgl64.Vec3{1, 72, 3}), NewLightning(world.EntitySpawnOpts{})} {
		wire := binaryNBT(t, w.EntityNBT(h))
		var data world.EntityData
		h.Type().DecodeNBT(wire, &data)
		if _, ok := data.Data.(*StationaryBehaviour); !ok || h.Type().EncodeNBT(&data) != nil {
			t.Errorf("unexpected stationary state for %s", h.Type().EncodeEntity())
		}
		if h.Type() == TextType && wire["NameTag"] != "label" {
			t.Error("lost text label")
		}
	}
}

func TestObjectBinaryNBTItemFrame(t *testing.T) {
	src := block.ItemFrame{Glowing: true, Rotations: 6, DropChance: .75, Item: item.NewStack(item.Diamond{}, 1).WithCustomName("Gem")}
	wire := binaryNBT(t, src.EncodeNBT())
	got := (block.ItemFrame{Glowing: true}).DecodeNBT(wire).(block.ItemFrame)
	if !got.Item.Equal(src.Item) || got.Rotations != src.Rotations || got.DropChance != src.DropChance || wire["id"] != "GlowItemFrame" {
		t.Error("lost frame item, rotation, drop chance or type")
	}
}
