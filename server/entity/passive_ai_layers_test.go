package entity

import (
	"slices"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func passiveTestWorld(t *testing.T, run func(*world.Tx)) {
	t.Helper()
	w := world.Config{Synchronous: true, Seed: 31, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.SetDifficulty(world.DifficultyNormal)
	mustDo(t, w, run)
}

func passiveTestMob(t *testing.T, tx *world.Tx, h *world.EntityHandle) *Mob {
	t.Helper()
	m, ok := mobOf(tx.AddEntity(h))
	if !ok {
		t.Fatalf("%s has no AI", h.Type().EncodeEntity())
	}
	m.AI.start(m)
	return m
}

// Check the actual visitation order, including failed searches and the
// skipped levels of the lying cat. Rabbit predicates can change on a match.
func TestS31BlockVisits(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		radius, first, last, delay int
		distance                   float64
		interval                   int
	}{
		{"cat lying", 8, -2, 6, 40, 1, 40},
		{"cat sitting", 8, 0, 1, 0, 1, 40},
		{"fox", 12, 0, 1, 0, 2, 100},
		{"rabbit", 16, 0, 1, 0, 1, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			passiveTestWorld(t, func(tx *world.Tx) {
				opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
				fillFlatFloor(tx, -4, 4, -4, 4, 63, block.Grass{})
				m := passiveTestMob(t, tx, NewCat(opts))
				m.AI.onGround = true
				old := moveToBlock{verticalStart: tc.first, startDelay: tc.delay, acceptedDistance: tc.distance, recalcInterval: tc.interval}
				var visit blockVisit
				var order []cube.Pos
				check := func(_ *Mob, p cube.Pos) bool {
					order = append(order, p)
					return false
				}
				seed := vanilla.NewXoroshiroRandom(31)
				*m.Random() = seed
				old.canUse(m, tc.radius, tc.last, check)
				want, draws := order, m.Random().State()
				order = nil
				*m.Random() = seed
				if visit.search(m, tc.radius, tc.first, tc.last, tc.delay, check) || len(order) == 0 || !slices.Equal(order, want) {
					t.Fatal("failed search changed its block order")
				}
				if visit.nextStartTick != old.nextStartTick || m.Random().State() != draws {
					t.Fatal("search changed its cooldown or random draws")
				}
				target := cube.Pos{3, 63 + tc.first, 0}
				valid := func(_ *Mob, pos cube.Pos) bool { return pos == target }
				for range old.nextStartTick {
					if visit.search(m, tc.radius, tc.first, tc.last, tc.delay, valid) {
						t.Fatal("search before cooldown expired")
					}
				}
				if !visit.search(m, tc.radius, tc.first, tc.last, tc.delay, valid) || visit.pos != target {
					t.Fatal("missed target after cooldown")
				}
				old.pos = target
				*m.Random() = seed
				old.start(m, 1)
				draws = m.Random().State()
				m.Navigation().Stop()
				*m.Random() = seed
				visit.start(m, 1)
				if visit.maxStay != old.maxStayTicks || m.Random().State() != draws {
					t.Fatal("stay duration or random draws changed")
				}
				for i := range tc.interval + 2 {
					if i == tc.interval {
						m.data.Pos = target.Side(cube.FaceUp).Vec3Centre().Add(mgl64.Vec3{tc.distance, 0, 0})
					} else if i > tc.interval {
						m.data.Pos[0] -= .01
					}
					old.tick(m, 1)
					visit.tick(m, 1, tc.distance, tc.interval)
					if old.reached != visit.reached || old.tryTicks != visit.travel {
						t.Fatalf("arrival changed at tick %d", i)
					}
				}
				for _, ticks := range []int{-visit.maxStay - 1, -visit.maxStay, 1200, 1201} {
					visit.travel, old.tryTicks = ticks, ticks
					if visit.canStay(m, valid) != old.canContinueToUse(m, valid) {
						t.Errorf("stay changed at %d ticks", ticks)
					}
				}
			})
		})
	}
}

func TestS31CatGiftLanding(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		m := passiveTestMob(t, tx, NewCat(opts))
		floor := cube.Pos{3, 63, 0}
		tx.SetBlock(floor, block.Stone{}, nil)
		dest := mgl64.Vec3{3.5, 67, .5}
		if got, ok := catGiftLanding(m, dest); !ok || got != floor.Side(cube.FaceUp).Vec3Middle() {
			t.Errorf("landing = %v, %v", got, ok)
		}
		tx.SetLiquid(floor.Side(cube.FaceUp), block.Water{Depth: 8})
		if _, ok := catGiftLanding(m, dest); ok {
			t.Error("accepted a landing in water")
		}
		if _, ok := catGiftLanding(m, mgl64.Vec3{5000, 66, 5000}); ok {
			t.Error("accepted a landing in an unloaded chunk")
		}
	})
}

func TestS31TurtlePrey(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		turtle := tx.AddEntity(NewTurtle(opts)).(*Turtle)
		for _, h := range []*world.EntityHandle{NewWolf(opts, WolfBehaviourConfig{}), NewCat(opts), NewOcelot(opts)} {
			m := passiveTestMob(t, tx, h)
			m.Behaviour().(interface{ registerGoals(*Mob) }).registerGoals(m)
			var prey *nearestAttackableTargetGoal
			for i := range m.AI.Targets.Len() {
				target, _ := m.AI.Targets.At(i)
				switch g := target.(type) {
				case nonTameRandomTargetGoal:
					if g.IsType(turtle) {
						prey = g.nearestAttackableTargetGoal
					}
				case *nearestAttackableTargetGoal:
					if g.IsType != nil && g.IsType(turtle) {
						prey = g
					}
				}
			}
			if prey == nil || prey.Selector == nil {
				t.Fatalf("%T missing turtle selector", m.Self)
			}
			turtle.SetAge(0)
			if prey.Selector(m, turtle) {
				t.Errorf("%T targets adult turtles", m.Self)
			}
			turtle.SetAge(-1)
			if !prey.Selector(m, turtle) {
				t.Errorf("%T ignores a hatchling on land", m.Self)
			}
			tx.SetLiquid(m.BlockPos(), block.Water{Depth: 8})
			if prey.Selector(m, turtle) {
				t.Errorf("%T targets a swimming hatchling", m.Self)
			}
			tx.SetLiquid(m.BlockPos(), nil)
		}
	})
}

func TestS31ParrotAndFrog(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		parrot := passiveTestMob(t, tx, NewParrot(opts))
		player := addDespawnPlayer(tx, .5)
		stand := tx.AddEntity(NewArmourStand(opts))
		frog := tx.AddEntity(NewFrog(opts))
		follow := newFollowMobGoal(1, 3, 7)
		if parrotRecognisesMob(player) || parrotRecognisesMob(stand) || !follow.CanUse(parrot) || follow.following != frog.H() {
			t.Error("parrot should follow the frog and ignore the player and armour stand")
		}
		if frogCanEat(parrot.Self) || !frogCanEat(tx.AddEntity(NewMagmaCubeWithSize(opts, 1))) {
			t.Error("frog should only eat the small magma cube")
		}
		if parrotOwnerInWater(tx, player) {
			t.Error("dry shoulder counted as wet")
		}
		tx.SetLiquid(cube.Pos{0, 65, -1}, block.Water{Depth: 8})
		if !parrotOwnerInWater(tx, player) {
			t.Error("missed water touching the player's shoulder")
		}
		tx.SetLiquid(parrot.BlockPos(), block.Water{Depth: 8})
		if parrotOwnerInWater(tx, parrot.Self) {
			t.Error("ignored the mob's cached water state")
		}
	})
}

func TestS31FoxAndPandaPickupDelay(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}
		fox := passiveTestMob(t, tx, NewFox(opts))
		panda := passiveTestMob(t, tx, NewPanda(opts))
		drop := tx.AddEntity(NewItemPickupDelay(opts, item.NewStack(block.Bamboo{}, 1), -time.Nanosecond)).(*Ent)
		search := &foxSearchForItemsGoal{}
		if len(search.items(fox)) != 0 || pandaGroundFood(panda, 6) != nil {
			t.Error("negative pickup delay treated as zero")
		}
		drop.SetItemPickupDelay(0)
		if items := search.items(fox); len(items) != 1 || items[0] != drop || pandaGroundFood(panda, 6) != drop {
			t.Error("zero-delay bamboo missed")
		}
	})
}
