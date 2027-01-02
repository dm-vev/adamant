package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item/potion"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestS30WitchSavedState(t *testing.T) {
	attr := []any{map[string]any{"Name": "minecraft:health", "Current": float32(15), "Base": float32(31)}}
	for _, tc := range []struct {
		name             string
		nbt              map[string]any
		current, maximum float64
	}{
		{"default", nil, 26, 26},
		{"root wins without state", map[string]any{"Attributes": attr, "Health": float32(5)}, 5, 31},
		{"stale root", map[string]any{"Attributes": attr, "Health": float32(3), "MaxHealth": float32(11),
			"adamant:state": map[string]any{"RaidWave": int32(2)}}, 15, 31},
		{"explicit zero", map[string]any{"Attributes": attr, "adamant:state": map[string]any{"Health": float32(0)}}, 0, 31},
		{"partial legacy", map[string]any{"Health": float32(9), "adamant:java": map[string]any{"MaxHealth": float32(32)}}, 9, 32},
		{"wrong scalar type", map[string]any{"Attributes": attr, "adamant:state": map[string]any{"Health": int32(6)}}, 15, 31},
	} {
		var data world.EntityData
		entityWitchType.DecodeNBT(tc.nbt, &data)
		h := data.Data.(*witchBehaviour).health
		if h.Health() != tc.current || h.MaxHealth() != tc.maximum {
			t.Errorf("%s: health %v/%v, want %v/%v", tc.name, h.Health(), h.MaxHealth(), tc.current, tc.maximum)
		}
	}
	tags := map[string]any{
		"RaidID": int64(19), "RaidWave": int32(3), "RaidLeader": byte(1),
		"DrinkingPotion": byte(1), "DrinkPotionId": int32(potion.Healing().Uint8()),
		"adamant:state": map[string]any{"RaidLeader": byte(0), "PotionUseTime": int32(7)},
	}
	var data world.EntityData
	entityWitchType.DecodeNBT(tags, &data)
	b := data.Data.(*witchBehaviour)
	if b.raidID != 19 || b.raidWave != 3 || b.raidLeader || !b.drinking || b.potionUseTime != 7 || b.drinkPotion != potion.Healing() {
		t.Error("partial witch state lost root fields or ignored an explicit false")
	}
	if tags["RaidLeader"] != byte(1) || tags["PotionUseTime"] != nil {
		t.Error("decoding modified the root compound")
	}
}

func TestS30WitchWaterBreathing(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		w := tx.AddEntity(NewWitch(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}})).(*witch)
		m, _ := mobOf(w)
		m.AI.EyeHeight = 1.62
		eye := m.EyeY() - w.Position()[1]
		// Replay the same successful first potion roll at both depths.
		for _, depth := range []float64{eye, math.Nextafter(eye, math.Inf(1))} {
			r := vanilla.NewLegacyRandom(4096)
			m.AI.random, m.AI.waterHeight = &r, depth
			w.behaviour().tickPotions(m)
			if w.UsingItem() != (depth > eye) {
				t.Errorf("drinking at water height %.17g with eyes at %.17g: %t", depth, eye, w.UsingItem())
			}
		}
		if b := w.behaviour(); b.drinkPotion != potion.WaterBreathing() || b.potionUseTime != 32 {
			t.Error("submerged witch did not start drinking water breathing")
		}
	})
}

func TestS30WanderingTraderReturnHome(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		patrolGround(tx)
		trader := tx.AddEntity(NewWanderingTrader(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}})).(*wanderingTrader)
		m, _ := mobOf(trader)
		m.AI.start(m)
		m.AI.onGround = true
		trader.b().registerGoals(m)
		var goal Goal
		for i := range m.AI.Goals.Len() {
			g, _ := m.AI.Goals.At(i)
			if g.Flags() != GoalMove {
				continue
			}
			switch g.(type) {
			case *panicGoal, *wanderToPositionGoal, *randomStrollGoal, *avoidEntityGoal:
				continue
			}
			goal = g
		}
		if goal == nil {
			t.Error("missing priority 4 return home goal")
			return
		}
		m.SetHome(m.BlockPos(), 10)
		r := vanilla.NewLegacyRandom(71)
		m.AI.random = &r
		before := r.State()
		if goal.CanUse(m) || r.State() != before {
			t.Error("trader at home tried to pick a destination")
		}
		m.SetHome(cube.Pos{12, 64, 0}, 10)
		// Compare the destinations and every random draw with the shared
		// Java goal, including attempts with no reachable destination.
		reference := &moveTowardsRestrictionGoal{speedModifier: .35}
		for range 32 {
			start := r
			want := reference.CanUse(m)
			end := r.State()
			r = start
			if goal.CanUse(m) != want || r.State() != end {
				t.Error("trader return path selection diverged from MoveTowardsRestrictionGoal")
				return
			}
			if !want {
				continue
			}
			if starter, ok := goal.(goalStarter); ok {
				starter.Start(m)
			}
			if pos, ok := m.AI.nav.TargetPos(); !ok || pos != cube.PosFromVec3(reference.wanted) {
				t.Errorf("trader targeted %v, want %v", pos, reference.wanted)
			}
			if !goalCanContinue(goal, m) || m.AI.nav.speedModifier != .35 {
				t.Error("trader did not follow its home path at speed 0.35")
			}
			if stopper, ok := goal.(goalStopper); ok {
				stopper.Stop(m)
			}
			if m.AI.nav.IsDone() {
				t.Error("interrupting return home cancelled the path")
			}
			m.AI.nav.Stop()
			if goalCanContinue(goal, m) {
				t.Error("trader kept returning after its path ended")
			}
			return
		}
		t.Error("trader found no home path over open ground")
	})
}
