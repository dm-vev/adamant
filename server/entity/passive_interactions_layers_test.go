package entity

import (
	"slices"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/cube/trace"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/go-gl/mathgl/mgl64"
)

func TestS31SpawnVariants(t *testing.T) {
	if !slices.Equal(farmVariants.PigSounds, templateSpawnRegistry.PigSounds) {
		t.Fatal("pig sound choices changed order")
	}
	for _, group := range [][]string{templateSpawnRegistry.WarmBiomes, templateSpawnRegistry.ColdBiomes, {"minecraft:plains"}} {
		for _, id := range group {
			if farmClimate(id) != templateFarmTemperature(id) {
				t.Errorf("wrong farm climate for %s", id)
			}
		}
	}
	passiveTestWorld(t, func(tx *world.Tx) {
		pos := cube.Pos{-2, 64, -5}
		opts := world.EntitySpawnOpts{Position: pos.Vec3Middle(), SpawnReason: "natural", SpawnSeed: 31}
		for _, b := range []world.Biome{biome.Plains{}, biome.Desert{}, biome.SnowyPlains{}} {
			tx.SetBiome(pos, b)
			pig := tx.AddEntity(NewPig(opts)).(*Pig)
			cow := tx.AddEntity(NewCow(opts)).(*Cow)
			chicken := tx.AddEntity(NewChicken(opts, ChickenBehaviourConfig{})).(*Chicken)
			wolf := tx.AddEntity(NewWolf(opts, WolfBehaviourConfig{})).(*Wolf)
			rabbit := tx.AddEntity(NewRabbit(opts)).(*Rabbit)
			id := spawnBiome(pig.Ent)
			want := templateFarmTemperature(id)
			if id != "minecraft:"+world.CanonicalBiomeName(b) || pig.behaviour().ClimateVariant() != want || cow.behaviour().ClimateVariant() != want || chicken.ClimateVariant() != want {
				t.Errorf("wrong farm variants for %s, want %s", id, want)
			}
			r := vanilla.NewXoroshiroRandom(opts.SpawnSeed)
			sounds := templateSpawnRegistry.PigSounds
			if pig.behaviour().SoundVariant() != strings.TrimPrefix(sounds[r.NextInt(int32(len(sounds)))], "minecraft:") {
				t.Errorf("wrong pig sound for %s", id)
			}
			r = vanilla.NewXoroshiroRandom(opts.SpawnSeed)
			if wolf.Variant() != wolfVariantIn(id) || rabbit.Variant() != rabbitVariantIn(id, int(r.NextInt(100))) {
				t.Errorf("wrong wolf or rabbit variant for %s", id)
			}
		}
	})
}

func TestS31ArmadilloThreats(t *testing.T) {
	for _, typ := range DefaultRegistry.Types() {
		id := typ.EncodeEntity()
		if armadilloFearsSpecies(id) != hostileUndead(id) {
			t.Errorf("undead classification changed for %s", id)
		}
	}
}

func TestS31UniversalAnger(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spawn func(world.EntitySpawnOpts) *world.EntityHandle
		alert bool
	}{
		{"bee", NewBee, true},
		{"wolf", func(o world.EntitySpawnOpts) *world.EntityHandle { return NewWolf(o, WolfBehaviourConfig{}) }, true},
		{"iron golem", NewIronGolem, false},
		{"polar bear", NewPolarBear, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			passiveTestWorld(t, func(tx *world.Tx) {
				opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
				m := passiveTestMob(t, tx, tc.spawn(opts))
				m.Behaviour().(interface{ registerGoals(*Mob) }).registerGoals(m)
				opts.Position[0] += 3
				other := passiveTestMob(t, tx, tc.spawn(opts))
				var reset *resetUniversalAngerTargetGoal
				for i := range m.AI.Targets.Len() {
					target, _ := m.AI.Targets.At(i)
					if goal, ok := target.(*resetUniversalAngerTargetGoal); ok {
						reset = goal
					}
				}
				m.AI.SetLastHurtBy(addDespawnPlayer(tx, 2))
				if reset == nil || reset.CanUse(m) {
					t.Fatal("expected a disabled universal anger goal")
				}
				if err := tx.World().SetGameRule("universal_anger", true); err != nil {
					t.Fatal(err)
				}
				if !reset.CanUse(m) {
					t.Fatal("ignored the first player hit")
				}
				reset.Start(m)
				angry := func(m *Mob) bool { return m.Behaviour().(interface{ angry() bool }).angry() }
				if !angry(m) || angry(other) != tc.alert || reset.CanUse(m) {
					t.Error("incorrect anger propagation or repeated response to one hit")
				}
			})
		})
	}
}

func TestS31GolemTargetsAndSnowball(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		iron := passiveTestMob(t, tx, NewIronGolem(opts))
		snow := passiveTestMob(t, tx, NewSnowGolem(opts))
		creeper := tx.AddEntity(NewCreeper(opts))
		blaze := tx.AddEntity(NewBlaze(opts))
		for _, m := range []*Mob{iron, snow} {
			m.Behaviour().(interface{ registerGoals(*Mob) }).registerGoals(m)
			found := false
			for i := range m.AI.Targets.Len() {
				target, _ := m.AI.Targets.At(i)
				g, ok := target.(*nearestAttackableTargetGoal)
				if !ok || g.IsType == nil || !g.IsType(blaze) {
					continue
				}
				found = true
				if g.IsType(creeper) != (m == snow) || g.IsType(iron.Self) {
					t.Errorf("%T has incorrect enemy targets", m.Self)
				}
			}
			if !found {
				t.Errorf("%T has no enemy target goal", m.Self)
			}
		}
		projectile := tx.AddEntity(newGolemSnowball(opts, snow.Self)).(*Ent)
		conf := projectile.Behaviour().(*ProjectileBehaviour).conf
		if projectile.H().Type() != entitySnowballType || conf.Owner != snow.H() || conf.Hit == nil || conf.targetDamage(blaze) != 3 || conf.targetDamage(creeper) != 0 {
			t.Fatal("snowball lost its owner, type, hit callback or target damage")
		}
		for _, target := range []world.Entity{creeper, blaze} {
			hit, ok := trace.EntityIntercept(target, mgl64.Vec3{-2, 64.5, .5}, mgl64.Vec3{2, 64.5, .5})
			if !ok {
				t.Fatalf("no intercept with %T", target)
			}
			living := target.(Living)
			before := living.Health()
			conf.Hit(projectile, tx, hit)
			if got := before - living.Health(); got != conf.targetDamage(target) {
				t.Errorf("callback did %v damage to %T", got, target)
			}
		}
	})
}

func TestS31HorseRiders(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}, SpawnReason: "natural", SpawnSeed: 31}
		mount := mountFromEntity(tx.AddEntity(NewZombieHorse(opts)))
		rider := mount.b().passengers[0]
		if rider == nil || rider.Type().EncodeEntity() != "minecraft:zombie" {
			t.Fatal("natural zombie horse has no zombie rider")
		}
		zombie, _ := rider.Entity(tx)
		main, _ := zombie.(interface {
			HeldItems() (item.Stack, item.Stack)
		}).HeldItems()
		if spear, ok := main.Item().(item.Spear); !ok || spear.Tier != item.ToolTierIron {
			t.Error("zombie rider lacks its iron spear")
		}
		skeleton := trapSkeleton(tx, tx.LocalDifficulty(cube.PosFromVec3(opts.Position)), opts.Position)
		m, ok := mobOf(skeleton)
		if !ok || !m.PersistenceRequired() || !m.AI.hurtCooldown || m.AI.hurtTick != tx.CurrentTick()+40 {
			t.Fatal("trap rider lost its persistence or 60-tick protection")
		}
		gear, ok := equipmentHolderOf(skeleton)
		if !ok || gear.equipment(slotHead).Empty() || !itemNamed(*gear.equipment(slotMainhand), "minecraft:bow") {
			t.Error("trap rider lacks a helmet or bow")
		}
	})
}

func TestS31TraderLlama(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		m := passiveTestMob(t, tx, NewTraderLlama(opts))
		llama := mountFromEntity(m.Self)
		knot := tx.AddEntity(NewLeashKnot(opts, m.BlockPos()))
		if !llama.AttachLeash(knot, tx) || !llama.leashedToKnot(tx) || llama.llamaBehaviour().ledByTrader(m.Ent, tx) {
			t.Fatal("llama failed to recognise its fence knot")
		}
		llama.DetachLeash(tx, false)
		trader := passiveTestMob(t, tx, NewWanderingTrader(opts))
		trader.Self.(*wanderingTrader).SetDespawnDelay(80)
		if !llama.AttachLeash(trader.Self, tx) || llama.leashedToKnot(tx) || llama.llamaBehaviour().traderLlamaDespawn(m.Ent, tx) || llama.llamaBehaviour().traderDespawn != 79 {
			t.Fatal("llama failed to sync its trader's despawn delay")
		}
		attacker := tx.AddEntity(NewZombie(opts))
		trader.AI.tickCount = 42
		trader.AI.SetLastHurtBy(attacker)
		g := traderLlamaDefendTraderGoal{targetGoal: newTargetGoal(false, false), stamp: -1}
		if !g.CanUse(m) {
			t.Fatal("trader's attacker was missed")
		}
		g.Start(m)
		if m.Target() == nil || m.Target().H() != attacker.H() || g.stamp != 42 || g.CanUse(m) {
			t.Error("llama did not defend against the attacker exactly once")
		}
	})
}

func TestS31NetherAgeAndSaddle(t *testing.T) {
	opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
	for _, age := range []int{-1, 0, 1} {
		for _, h := range []*world.EntityHandle{
			opts.New(hoglinType, hoglinConfig{age: age}),
			opts.New(zoglinType, zoglinConfig{age: age}),
			opts.New(entityStriderType, striderConfig{Age: age}),
		} {
			if h.WorldlessEntity(nil).(interface{ Baby() bool }).Baby() != (age < 0) {
				t.Errorf("%s baby flag changed at age %d", h.Type().EncodeEntity(), age)
			}
		}
	}
	passiveTestWorld(t, func(tx *world.Tx) {
		s := tx.AddEntity(opts.New(entityStriderType, striderConfig{Saddled: true})).(*strider)
		rider := tx.AddEntity(NewZombie(opts))
		if !s.Mount(tx, rider) || s.ShearEquipment(tx, nil) || !s.Saddled() {
			t.Fatal("could not keep the saddle while mounted")
		}
		s.Dismount(tx, rider)
		if !s.ShearEquipment(tx, nil) || s.Saddled() || s.ShearEquipment(tx, nil) {
			t.Error("expected exactly one successful shearing after dismount")
		}
	})
}
