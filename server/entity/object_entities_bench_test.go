package entity

import (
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
)

func TestObjectEntitiesArmourStandNBTRoundTrip(t *testing.T) {
	source := armourStandBehaviourConfig{
		PoseIndex: 12,
		MainHand:  item.NewStack(item.Sword{Tier: item.ToolTierStone}, 1),
		OffHand:   item.NewStack(item.Diamond{}, 3),
	}.New()
	tier := item.ArmourTierIron{}
	source.Armour().SetHelmet(item.NewStack(item.Helmet{Tier: tier}, 1))
	source.Armour().SetChestplate(item.NewStack(item.Chestplate{Tier: tier}, 1))
	source.Armour().SetLeggings(item.NewStack(item.Leggings{Tier: tier}, 1))
	source.Armour().SetBoots(item.NewStack(item.Boots{Tier: tier}, 1))

	saved := entityArmourStandType.EncodeNBT(&world.EntityData{Data: source})
	var data world.EntityData
	entityArmourStandType.DecodeNBT(saved, &data)
	got := data.Data.(*armourStandBehaviour)
	if got.PoseIndex() != 12 {
		t.Errorf("pose = %d, want 12", got.PoseIndex())
	}
	slots := func(a *armourStandBehaviour) []item.Stack {
		main, off := a.HeldItems()
		armour := a.Armour()
		return []item.Stack{main, off, armour.Helmet(), armour.Chestplate(), armour.Leggings(), armour.Boots()}
	}
	actual := slots(got)
	for i, want := range slots(source) {
		if want.Empty() || !actual[i].Equal(want) {
			t.Errorf("slot %d = %v, want %v", i, actual[i], want)
		}
	}
}

func TestObjectEntitiesAreaEffectCloudNBTRoundTrip(t *testing.T) {
	source := AreaEffectCloudBehaviourConfig{
		Radius: 2.25, Duration: 1750 * time.Millisecond, Particle: CloudParticleDragonBreath,
		Potion:  potion.Swiftness(),
		Effects: []effect.Effect{effect.NewInfinite(effect.JumpBoost, 2), effect.NewAmbient(effect.Resistance, 1, 4*time.Second)},
	}.New()
	saved := entityAreaEffectCloudType.EncodeNBT(&world.EntityData{Data: source})
	var data world.EntityData
	entityAreaEffectCloudType.DecodeNBT(saved, &data)
	got := data.Data.(*AreaEffectCloudBehaviour)
	if got.Radius() != source.Radius() || got.duration != source.duration || got.Particle() != source.Particle() {
		t.Errorf("radius = %v, duration = %v, particle = %v", got.Radius(), got.duration, got.Particle())
	}
	if actual, want := got.Effects(), source.Effects(); !slices.Equal(actual, want) {
		t.Errorf("effects = %v, want %v", actual, want)
	}
}

func TestObjectEntitiesPaintingNBTRoundTrip(t *testing.T) {
	motive := PaintingMotive{Name: "backyard", Width: 3, Height: 4}
	pos := cube.Pos{-3, 70, 5}
	box := paintingBox(pos, cube.East, motive)
	data := world.EntityData{Pos: box.Min().Add(box.Max()).Mul(0.5)}
	paintingConfig{motive: motive, facing: cube.East, pos: pos}.Apply(&data)
	saved := entityPaintingType.EncodeNBT(&data)
	if saved["Motif"] != motive.Name || saved["Dir"] != byte(3) || saved["Direction"] != byte(3) {
		t.Fatalf("unexpected painting tags %v", saved)
	}
	// Older saves may only have the Direction tag.
	delete(saved, "Dir")
	loaded := world.EntityData{Pos: data.Pos}
	entityPaintingType.DecodeNBT(saved, &loaded)
	got := loaded.Data.(*paintingBehaviour)
	if got.motive != motive || got.facing != cube.East || got.pos != pos {
		t.Errorf("decoded painting = %+v", got)
	}
}

func BenchmarkItemEscapeFlags(b *testing.B) {
	names := [...]string{
		"minecraft:air", "minecraft:stone", "minecraft:oak_stairs", "minecraft:water",
		"minecraft:oak_slab", "minecraft:waxed_oxidized_cut_copper_stairs", "minecraft:chest", "custom:stone",
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		nativeItemEscapeFlags(names[i%len(names)])
		i++
	}
}

func BenchmarkItemBehaviourTick(b *testing.B) {
	for _, tc := range []struct {
		name  string
		block world.Block
	}{
		{"Air", block.Air{}},
		{"Stone", block.Stone{}},
		{"Stairs", block.Stairs{Block: block.Stone{}}},
		{"Water", block.Water{Still: true, Depth: 8}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := world.Config{Synchronous: true}.New()
			b.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				pos := mgl64.Vec3{8.5, 64.25, 8.5}
				cell := cube.PosFromVec3(pos)
				if liquid, ok := tc.block.(world.Liquid); ok {
					tx.SetLiquid(cell, liquid)
				} else {
					tx.SetBlock(cell, tc.block, nil)
				}
				e := tx.AddEntity(NewItemPickupDelay(world.EntitySpawnOpts{Position: pos}, item.NewStack(item.Diamond{}, 1), time.Hour)).(*Ent)
				i := e.Behaviour().(*ItemBehaviour)
				e.data.Age = time.Second
				b.ReportAllocs()
				for b.Loop() {
					// Restart in the same cell, including after a successful escape.
					e.data.Pos, e.data.Vel = pos, mgl64.Vec3{}
					i.passive.mc.nativeBoxSet = false
					i.Tick(e, tx).releaseViewers()
				}
			})
		})
	}
}

func BenchmarkAreaEffectCloudBehaviourTick(b *testing.B) {
	for _, tc := range []struct {
		name  string
		age   time.Duration
		extra []effect.Effect
	}{
		{"BetweenScans", 1050 * time.Millisecond, nil},
		{"Potion", time.Second, nil},
		{"PotionAndExtra", time.Second, []effect.Effect{effect.New(effect.JumpBoost, 1, time.Minute)}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := world.Config{Synchronous: true}.New()
			b.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8.5, 64, 8.5}}
				e := tx.AddEntity(opts.New(entityAreaEffectCloudType, AreaEffectCloudBehaviourConfig{
					Potion: potion.Swiftness(), Effects: tc.extra,
				})).(*Ent)
				cloud := e.Behaviour().(*AreaEffectCloudBehaviour)
				// Hold age fixed so every iteration measures the same phase.
				e.data.Age = tc.age
				b.ReportAllocs()
				for b.Loop() {
					cloud.Tick(e, tx)
				}
			})
		})
	}
}
