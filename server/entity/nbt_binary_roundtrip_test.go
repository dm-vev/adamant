package entity

import (
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func binaryNBT(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	raw, err := nbt.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := nbt.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return wire
}

type binaryNBTCase struct {
	typ           world.EntityType
	conf          world.EntityConfig
	native, state map[string]any
}

func TestBinaryNBTRoundTrip(t *testing.T) {
	const bolt = "ce313221-bf09-44ed-8f6e-987654321abc"
	const ticks = int64(1<<35 + 411)
	flower := item.NewStack(block.Flower{Type: block.Poppy()}, 1).WithCustomName("Poppy")
	ore := item.NewStack(item.Diamond{}, 13).WithCustomName("Cargo").WithLore("first", "second")
	body := item.NewStack(block.Stone{}, 1).WithLore("solid", "stone")
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1).Damage(271).WithCustomName("Loot").WithLore("one", "two")
	for _, tc := range []binaryNBTCase{
		{entityGoatType, goatConfig{Health: 5.5, Age: -901, Screaming: true, RightHorn: true}, nil,
			map[string]any{"Age": int32(-901), "IsScreamingGoat": byte(1), "HasLeftHorn": byte(0), "HasRightHorn": byte(1)}},
		{entitySnifferType, snifferConfig{Health: 8, Age: 789, Explored: []cube.Pos{{-40000, 73, 92}, {21, -32, 7}}}, nil,
			map[string]any{"Age": int32(789), "ExploredPositions": []int32{-40000, 73, 92, 21, -32, 7}}},
		{entityArmadilloType, armadilloConfig{Health: 7, Age: -800, ScuteTicks: 7134, State: armadilloUnrolling}, nil,
			map[string]any{"Age": int32(-800), "scute_time": int32(7134), "state": "unrolling"}},
		{SulfurCubeType, SulfurCubeBehaviourConfig{Health: 4, Size: 2, Age: 391, PickupTimer: 315, Fuse: 17, FromBucket: true, BodyItem: body},
			map[string]any{"Size": byte(1), "Age": int32(391), "pickup_timer": int32(315), "fuse": int32(17), "from_bucket": byte(1)}, nil},
		{entityCopperGolemType, copperGolemBehaviourConfig{Health: 9, WeatherState: 2, State: int(CopperGolemDroppingItem), Waxed: true, NextWeatheringTick: ticks, Antenna: flower, Carried: ore},
			map[string]any{"weather_state": "weathered", "State": "dropping_item", "Waxed": byte(1), "next_weather_age": ticks}, nil},
		{entityBreezeType, breezeConfig{health: 17.5, healthSet: true, speed: .375}, nil, nil},
		{entityWitchType, witchConfig{Health: 10, drinking: true, PotionUseTime: 19, DrinkPotion: potion.FireResistance(), RaidID: ticks, RaidWave: 4, RaidLeader: true}, nil,
			map[string]any{"DrinkingPotion": byte(1), "PotionUseTime": int32(19), "DrinkPotionId": int32(12), "RaidID": ticks, "RaidWave": int32(4), "RaidLeader": byte(1)}},
		{entityBatType, batBehaviourConfig{Health: 3.5, Resting: true, Variant: 2},
			map[string]any{"Variant": int32(2)}, map[string]any{"Resting": byte(1), "BatFlags": byte(1)}},
		{turtleType, oceanWildlifeConfig{id: turtleType.id, maxHealth: 30, health: 12, healthSet: true, age: 420, air: 187, hasEgg: true, homeSet: true, homeX: -45000, homeY: 65, homeZ: 137},
			map[string]any{"Age": int32(420), "Air": int16(187), "has_egg": byte(1), "home_pos": []int32{-45000, 65, 137}}, nil},
		{entityStriderType, striderConfig{Health: 9, Age: -612, Saddled: true},
			map[string]any{"Saddle": byte(1), "IsBaby": byte(1)}, map[string]any{"Age": int32(-612), "Suffocating": byte(1), "BoostTime": int32(81), "BoostTimeMax": int32(574)}},
		{entityPolarBearType, polarBearConfig{Health: 17, Age: 552, Standing: true, AttackCooldown: 13}, nil,
			map[string]any{"Age": int32(552), "Standing": byte(1), "AttackCooldown": int32(13)}},
		{entityMooshroomType, mooshroomConfig{Health: 6.5, Age: -771, Variant: 1, LastLightningBolt: bolt}, nil,
			map[string]any{"Age": int32(-771), "Type": "brown", "LastLightningBolt": bolt}},
		{entityChickenType, ChickenBehaviourConfig{Health: 2, AgeTicks: -308, Variant: 2, EggLayTime: 8701, eggTimerSet: true, SoundVariant: "picky", Jockey: true},
			map[string]any{"Age": int32(-308), "EggLayTime": int32(8701), "variant": "minecraft:warm", "sound_variant": "minecraft:picky", "IsChickenJockey": byte(1)}, nil},
		{PigType, pigConfig{Health: 4, Age: 521, Saddled: true, Variant: 2, SoundVariant: "mini"},
			map[string]any{"Variant": int32(2)}, map[string]any{"Age": int32(521), "Saddle": byte(1), "variant": "minecraft:cold", "sound_variant": "minecraft:mini"}},
		{CowType, CowConfig{Health: 7.5, AgeTicks: -501, Variant: 1, SoundVariant: "moody"}, nil,
			map[string]any{"Age": int32(-501), "variant": "minecraft:warm", "sound_variant": "minecraft:moody"}},
		{entitySheepType, sheepConfig{Health: 4.5, AgeTicks: -309, WoolColor: 13, Sheared: true}, nil,
			map[string]any{"Age": int32(-309), "Color": byte(13), "Sheared": byte(1)}},
		{squidType, oceanWildlifeConfig{id: squidType.id, maxHealth: 10, health: 4.5, healthSet: true, age: -1764, air: -7},
			map[string]any{"Age": int32(-1764), "Air": int16(-7)}, nil},
		{EndCrystalType, EndCrystalBehaviourConfig{ExplosionSize: 9.25, ShowBase: false, PermanentlyInvulnerable: true, BeamTarget: &mgl64.Vec3{-40001, 103, 231}},
			map[string]any{"ShowBottom": byte(0), "Invulnerable": byte(1), "ExplosionSize": 9.25, "BlockTargetX": int32(-40001), "BlockTargetY": int32(103), "BlockTargetZ": int32(231)}, nil},
		{entityOminousItemSpawnerType, ominousItemSpawnerConfig{Item: sword, Delay: ticks},
			map[string]any{"spawn_item_after_ticks": ticks}, nil},
	} {
		t.Run(strings.TrimPrefix(tc.typ.EncodeEntity(), "minecraft:"), tc.run)
	}
}

func (tc binaryNBTCase) run(t *testing.T) {
	var data world.EntityData
	tc.conf.Apply(&data)
	entity := tc.typ.Open(nil, &world.EntityHandle{}, &data)
	// Exercise mutable attributes that spawn configs leave at their defaults.
	if mob, ok := entity.(Living); ok && tc.typ != turtleType && tc.typ != squidType {
		mob.SetMaxHealth(37.5)
	}
	if animal, ok := entity.(breeder); ok {
		*animal.breedingState() = breeding{inLove: 372, forcedAge: 534, ageLocked: true, loveCause: uuid.MustParse("ff001122-3344-4567-aabb-ccddeeff0123")}
	}
	if s, ok := data.Data.(*striderState); ok {
		s.speed, s.suffocating = .125, true
		s.steering = itemBasedSteering{boosting: true, boostTime: 81, boostTimeTotal: 574}
	}
	encoded := tc.typ.EncodeNBT(&data)
	t.Run("canonical", func(t *testing.T) {
		wire := binaryNBT(t, encoded)
		tc.checkTags(t, wire)
		tc.checkLoad(t, entity, wire)
	})
	if tc.state != nil {
		t.Run("partial", func(t *testing.T) {
			// A world may already have extended metadata while the species'
			// own tags still live at the root. Give breeders an overriding flag.
			m := maps.Clone(encoded)
			state := m["adamant:state"].(map[string]any)
			maps.Copy(m, state)
			extra := map[string]any{"SpawnReason": "BREEDING"}
			if locked, ok := state["AgeLocked"]; ok {
				extra["AgeLocked"], m["AgeLocked"] = locked, byte(0)
			}
			m["adamant:state"] = extra
			tc.checkLoad(t, entity, binaryNBT(t, m))
		})
	}
}

func (tc binaryNBTCase) checkTags(t *testing.T, m map[string]any) {
	t.Helper()
	check := func(got, want map[string]any) {
		t.Helper()
		for k, v := range want {
			if !reflect.DeepEqual(got[k], v) {
				t.Errorf("%s = %#v (%T), want %#v (%T)", k, got[k], got[k], v, v)
			}
		}
	}
	check(m, tc.native)
	state, _ := m["adamant:state"].(map[string]any)
	check(state, tc.state)
}

func (tc binaryNBTCase) checkLoad(t *testing.T, before world.Entity, wire map[string]any) {
	t.Helper()
	original := cloneNativeMobNBT(wire)
	data := world.EntityData{NativeNBT: cloneNativeMobNBT(wire)}
	tc.typ.DecodeNBT(wire, &data)
	if !reflect.DeepEqual(wire, original) || !reflect.DeepEqual(data.NativeNBT, original) {
		t.Error("decode changed the caller's tags or retained NBT")
	}
	// Rebuild tags from live state alone. Retained tags could mask a lost field.
	data.NativeNBT = nil
	tc.checkTags(t, binaryNBT(t, tc.typ.EncodeNBT(&data)))
	after := tc.typ.Open(nil, &world.EntityHandle{}, &data)
	if want, ok := before.(Living); ok {
		got := after.(Living)
		if got.Health() != want.Health() || got.MaxHealth() != want.MaxHealth() {
			t.Errorf("health = %g/%g, want %g/%g", got.Health(), got.MaxHealth(), want.Health(), want.MaxHealth())
		}
	}
	if animal, ok := before.(breeder); ok {
		got, want := after.(breeder).breedingState(), animal.breedingState()
		if got.inLove != want.inLove || got.forcedAge != want.forcedAge || got.ageLocked != want.ageLocked || got.loveCause != want.loveCause {
			t.Errorf("InLove=%d ForcedAge=%d AgeLocked=%t LoveCause=%s", got.inLove, got.forcedAge, got.ageLocked, got.loveCause)
		}
	}
	switch c := tc.conf.(type) {
	case SulfurCubeBehaviourConfig:
		if !data.Data.(*sulfurCubeBehaviour).bodyItem.Equal(c.BodyItem) {
			t.Error("body item changed")
		}
	case copperGolemBehaviourConfig:
		b := data.Data.(*copperGolemBehaviour)
		if !b.antenna.Equal(c.Antenna) || !b.carried.Equal(c.Carried) {
			t.Error("antenna or carried item changed")
		}
	case breezeConfig:
		if got := data.Data.(*breezeState).speed; got != c.speed {
			t.Errorf("speed = %g, want %g", got, c.speed)
		}
	case striderConfig:
		s := data.Data.(*striderState)
		if s.speed != .125 || !s.steering.boosting {
			t.Errorf("speed = %g, boosting = %t", s.speed, s.steering.boosting)
		}
	case oceanWildlifeConfig:
		if c.homeSet && !data.Data.(*oceanWildlifeBehaviour).homeSet {
			t.Error("lost home position")
		}
	case ominousItemSpawnerConfig:
		if !data.Data.(*ominousItemSpawnerBehaviour).item.Equal(c.Item) {
			t.Error("spawn item changed")
		}
	}
}

func TestBinaryNBTStatePrecedence(t *testing.T) {
	load := func(typ world.EntityType, m map[string]any) any {
		t.Helper()
		var d world.EntityData
		typ.DecodeNBT(binaryNBT(t, m), &d)
		return d.Data
	}
	t.Run("goat", func(t *testing.T) {
		b := load(entityGoatType, map[string]any{
			"Age": int32(-350), "IsScreamingGoat": byte(1), "HasLeftHorn": byte(0),
			"adamant:java": map[string]any{"Age": int32(0), "IsScreamingGoat": byte(0)},
		}).(*goatBehaviour)
		if b.age != 0 || b.screaming || b.leftHorn || !b.rightHorn {
			t.Errorf("age=%d screaming=%t horns=%t/%t", b.age, b.screaming, b.leftHorn, b.rightHorn)
		}
	})
	t.Run("armadillo", func(t *testing.T) {
		b := load(entityArmadilloType, map[string]any{
			"ScuteTime": int32(7214), "Rolling": byte(1),
			"adamant:state": map[string]any{"scute_time": int32(0), "state": "idle"},
		}).(*armadilloBehaviour)
		if b.scuteTime != 0 || b.state != armadilloIdle {
			t.Errorf("scute time=%d state=%d", b.scuteTime, b.state)
		}
		b = load(entityArmadilloType, map[string]any{
			"state": "rolling", "scute_time": int32(9412),
			"adamant:state": map[string]any{"Rolling": byte(0), "ScuteTime": int32(374)},
		}).(*armadilloBehaviour)
		if b.scuteTime != 374 || b.state != armadilloIdle {
			t.Errorf("legacy scute time=%d state=%d", b.scuteTime, b.state)
		}
	})
	t.Run("bat", func(t *testing.T) {
		b := load(entityBatType, map[string]any{
			"BatFlags": byte(1), "Health": float32(3.5), "MaxHealth": float32(9),
			"adamant:state": map[string]any{"Resting": byte(0)},
		}).(*batBehaviour)
		if b.resting || b.health.Health() != 3.5 || b.health.MaxHealth() != 9 {
			t.Errorf("resting=%t health=%g/%g", b.resting, b.health.Health(), b.health.MaxHealth())
		}
		b = load(entityBatType, map[string]any{
			"Resting": byte(1), "adamant:state": map[string]any{"BatFlags": byte(2)},
		}).(*batBehaviour)
		if b.resting {
			t.Error("top-level Resting overrode a cleared BatFlags bit")
		}
	})
	t.Run("copper_golem", func(t *testing.T) {
		b := load(entityCopperGolemType, map[string]any{"next_weather_age": int64(-2)}).(*copperGolemBehaviour)
		if !b.waxed {
			t.Error("lost the Java wax sentinel")
		}
	})
}

func TestBinaryNBTStriderAge(t *testing.T) {
	for _, tc := range []struct {
		name  string
		age   any
		baby  byte
		extra map[string]any
		want  int
	}{
		{"lifetime_baby", int16(21), 1, map[string]any{"BoostTime": int32(12)}, babyStartAge},
		{"lifetime_adult", int16(21), 0, nil, 0},
		{"species_zero", int32(0), 1, nil, 0},
		{"species_growing", int32(-671), 0, nil, -671},
		{"species_cooldown", int32(420), 1, nil, 420},
		{"state_adult", int16(21), 1, map[string]any{"Age": int32(0)}, 0},
		{"state_baby", int32(420), 0, map[string]any{"IsBaby": byte(1)}, babyStartAge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]any{"Age": tc.age, "IsBaby": tc.baby}
			if tc.extra != nil {
				m["adamant:state"] = tc.extra
			}
			wire := binaryNBT(t, m)
			var d world.EntityData
			entityStriderType.DecodeNBT(wire, &d)
			if got := d.Data.(*striderState).age; got != tc.want {
				t.Errorf("species age = %d, want %d", got, tc.want)
			}
			if !reflect.DeepEqual(wire, m) {
				t.Error("resolving Age and IsBaby changed the input tags")
			}
		})
	}
}

func TestBinaryNBTAir(t *testing.T) {
	for _, typ := range []oceanWildlifeType{turtleType, squidType} {
		for _, tc := range []struct {
			name string
			tags map[string]any
			want int16
		}{
			{"absent", map[string]any{}, 300},
			{"zero", map[string]any{"Air": int16(0)}, 0},
			{"positive", map[string]any{"Air": int16(241)}, 241},
			{"negative", map[string]any{"Air": int16(-13)}, -13},
		} {
			t.Run(typ.id+"/"+tc.name, func(t *testing.T) {
				var d world.EntityData
				typ.DecodeNBT(binaryNBT(t, tc.tags), &d)
				if got := d.Data.(*oceanWildlifeBehaviour).air; got != int(tc.want) {
					t.Errorf("decoded air = %d, want %d", got, tc.want)
				}
				saved := binaryNBT(t, typ.EncodeNBT(&d))
				if got := saved["Air"]; got != tc.want {
					t.Errorf("saved Air = %v (%T), want %d (int16)", got, got, tc.want)
				}
			})
		}
	}
}

func TestBinaryNBTPartialHealth(t *testing.T) {
	for _, tc := range []struct {
		name            string
		extra           map[string]any
		health, maximum float64
	}{
		{"attributes", map[string]any{"Age": int32(-45)}, 5, 11},
		{"current_override", map[string]any{"Health": float32(3)}, 3, 11},
		{"maximum_override", map[string]any{"MaxHealth": float32(9)}, 5, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]any{
				"Health": float32(7), "MaxHealth": float32(13),
				"Attributes":    []any{map[string]any{"Name": "minecraft:health", "Current": float32(5), "Base": float32(11)}},
				"adamant:state": tc.extra,
			}
			wire := binaryNBT(t, m)
			d := world.EntityData{NativeNBT: cloneNativeMobNBT(wire)}
			CowType.DecodeNBT(wire, &d)
			h := d.Data.(*CowBehaviour).health
			if h.Health() != tc.health || h.MaxHealth() != tc.maximum {
				t.Errorf("health = %g/%g, want %g/%g", h.Health(), h.MaxHealth(), tc.health, tc.maximum)
			}
			h.SetMaxHealth(2)
			CowType.EncodeNBT(&d)
			if !reflect.DeepEqual(wire, m) || !reflect.DeepEqual(d.NativeNBT, m) {
				t.Error("health update changed the input tags or retained NBT")
			}
		})
	}
}

// A retained legacy Health tag must not undo a later change to the native
// attributes when loading the next save.
func TestBinaryNBTUpdatedHealth(t *testing.T) {
	for _, typ := range []world.EntityType{PigType, CowType, entitySheepType} {
		t.Run(typ.EncodeEntity(), func(t *testing.T) {
			for _, key := range []string{"root", "adamant:state"} {
				m := map[string]any{"Health": float32(7), "MaxHealth": float32(13)}
				if key != "root" {
					m = map[string]any{key: m}
				}
				d := world.EntityData{NativeNBT: binaryNBT(t, m)}
				typ.DecodeNBT(d.NativeNBT, &d)
				typ.Open(nil, &world.EntityHandle{}, &d).(Living).SetMaxHealth(5)
				saved := binaryNBT(t, typ.EncodeNBT(&d))
				tags := saved
				if key != "root" {
					tags = saved[key].(map[string]any)
				}
				if tags["Health"] != float32(5) || tags["MaxHealth"] != float32(5) {
					t.Errorf("stale %s copies: %v/%v", key, tags["Health"], tags["MaxHealth"])
				}
				if key == "root" {
					// Older saves can have outdated root scalars alongside
					// the current attributes and species state.
					saved["Health"], saved["MaxHealth"] = float32(7), float32(13)
				}
				var restored world.EntityData
				typ.DecodeNBT(binaryNBT(t, saved), &restored)
				mob := typ.Open(nil, &world.EntityHandle{}, &restored).(Living)
				if mob.Health() != 5 || mob.MaxHealth() != 5 {
					t.Errorf("retained %s health = %g/%g, want 5/5", key, mob.Health(), mob.MaxHealth())
				}
			}
		})
	}
}

func TestBinaryNBTZeroMovement(t *testing.T) {
	b := breezeConfig{}.New()
	b.speed = 0
	var d world.EntityData
	entityBreezeType.DecodeNBT(binaryNBT(t, entityBreezeType.EncodeNBT(&world.EntityData{Data: b})), &d)
	if got := d.Data.(*breezeState).speed; got != 0 {
		t.Errorf("movement = %g, want 0", got)
	}
}
