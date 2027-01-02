package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func villagerLayerWorld(t *testing.T) *world.World {
	t.Helper()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestS30PatrolPlacement(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		const id = "minecraft:pillager"
		p := cube.Pos{-17, 64, 2}
		if patrolSpawnSpace(tx, p) || patrolSpawnFloor(tx, p) || tx.ChunkLoaded(world.ChunkPos{-2, 0}) {
			t.Error("patrol placement loaded or accepted an ungenerated column")
		}
		// Match both natural spawning predicates, including exceptions to
		// the general rules for solid, luminous and damaging blocks.
		for _, b := range []world.Block{
			block.Air{}, block.Stone{}, block.Bedrock{}, block.Glass{}, block.Barrier{}, block.Scaffolding{},
			block.Leaves{}, block.Ice{}, block.FrostedIce{}, block.Magma{}, block.WoodTrapdoor{},
			block.SoulSand{}, block.Mud{}, block.LitPumpkin{}, block.Pumpkin{Carved: true},
			block.RedstoneLamp{Lit: true}, block.Glowstone{}, block.Rail{}, block.RedstoneBlock{},
			block.Cactus{}, block.SweetBerries{}, block.PowderSnow{}, block.Flower{Type: block.WitherRose()},
			block.Campfire{}, block.Campfire{Extinguished: true}, block.Cauldron{FillLevel: 6, Liquid: block.CauldronLava},
			block.Water{Depth: 8, Still: true},
		} {
			tx.SetBlock(p, b, &world.SetOpts{DisableBlockUpdates: true, DisableRedstoneUpdates: true})
			if got, want := patrolSpawnSpace(tx, p), validEmptySpawnBlock(tx, p, id); got != want {
				t.Errorf("%T at feet: got %v, want %v", b, got, want)
			}
			if got, want := patrolSpawnFloor(tx, p), checkMobSpawnRules(tx, id, p.Side(cube.FaceUp)); got != want {
				t.Errorf("%T underfoot: got %v, want %v", b, got, want)
			}
		}
	})
}

func TestS30PatrolCaptain(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		p := cube.Pos{2, 64, 2}
		tx.SetBlock(p.Side(cube.FaceDown), block.Stone{}, nil)
		region := *tx.RegionRandom()
		firstOpen := vanilla.NewLegacyRandom(region.NextLong())
		want := p.Add(cube.Pos{int(firstOpen.NextInt(1000)) - 500, 0, int(firstOpen.NextInt(1000)) - 500})
		spawn := vanilla.NewLegacyRandom(73)
		if !spawnPatrolMember(tx, p, true, &spawn) {
			t.Error("leader failed to spawn")
			return
		}
		for e := range tx.Entities() {
			leader, ok := e.(*Pillager)
			if !ok {
				continue
			}
			s := leader.state()
			if !s.hasPatrolTarget || s.patrolTarget != want || s.random.State() != firstOpen.State() {
				t.Errorf("first patrol target %v, want %v using the first-open stream", s.patrolTarget, want)
			}
			if !leader.IsCaptain() || !ominousBanner(ominousBannerStack().Grow(1)) {
				t.Error("captain banner was not recognised")
			}
			for _, invalid := range []item.Stack{
				{}, item.NewStack(block.Banner{Colour: item.ColourWhite(), Illager: true}, 1),
				ominousBannerStack().WithCustomName("Renamed"),
			} {
				s.head = invalid
				if leader.IsCaptain() || ominousBanner(invalid) {
					t.Error("accepted an empty, incomplete or renamed banner")
				}
			}
			s.head, s.patrolLeader = ominousBannerStack(), false
			if leader.IsCaptain() {
				t.Error("a banner alone made a captain")
			}
			s.raidLeader = true
			if !leader.IsCaptain() {
				t.Error("raid leader wearing the banner was not a captain")
			}
			return
		}
		t.Error("missing patrol leader")
	})
}

func TestS30RaiderAlliesAndLeadership(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}}
		baby := tx.AddEntity(opts.New(entityVillagerType, villagerBehaviourConfig{Age: -20}))
		witch := tx.AddEntity(NewWitch(opts))
		vex := tx.AddEntity(NewVex(opts)).(*vex)
		for _, h := range []*world.EntityHandle{NewPillager(opts), NewVindicator(opts), NewEvoker(opts), NewRavager(opts)} {
			e := tx.AddEntity(h)
			m, _ := mobOf(e)
			id := h.Type().EncodeEntity()
			ravager := id == "minecraft:ravager"
			if !isRaiderEntity(e) || !alliedTo(m, witch) || raiderCanBeLeader(m) == ravager || m.CanAttack(baby) != ravager {
				t.Errorf("wrong raid, leadership or baby targeting rules for %s", id)
			}
			vex.state().vexOwner = h
			if alliedTo(m, vex) != (id == "minecraft:evoker") {
				t.Errorf("wrong vex alliance for %s", id)
			}
			vex.state().vexOwner = nil
			if alliedTo(m, vex) {
				t.Errorf("%s allied to an unowned vex", id)
			}
			if id == "minecraft:evoker" {
				state := illagerOf(m)
				state.spellTicks = 2
				state.customServerAiStep(m)
				if state.spellTicks != 1 {
					t.Error("evoker spell did not count down")
				}
			}
		}
		w, _ := mobOf(witch)
		v, _ := mobOf(vex)
		if !isRaiderEntity(witch) || raiderCanBeLeader(w) || isRaiderEntity(vex) || alliedTo(v, witch) {
			t.Error("wrong witch or vex raid membership")
		}
	})
}

func TestS30PillagerMainHandCharge(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		p := tx.AddEntity(NewPillager(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}})).(*Pillager)
		m, _ := mobOf(p)
		m.SetTarget(tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{5, 64, 2}})))
		g := &rangedCrossbowAttackGoal{attackRadiusSqr: 64, seeTime: 4}
		quick := item.NewStack(item.Crossbow{}, 1).WithEnchantments(item.NewEnchantment(enchantment.QuickCharge, 2))
		p.SetHeldItems(item.Stack{}, quick)
		if g.CanUse(m) {
			t.Error("offhand crossbow started an attack")
		}
		p.SetHeldItems(quick, item.NewStack(item.Crossbow{}, 1))
		if !g.CanUse(m) || !g.CanContinueToUse(m) {
			t.Error("main hand crossbow did not allow the attack")
			return
		}
		g.Tick(m)
		for range 14 {
			g.Tick(m)
		}
		if !p.Charging() || p.CrossbowCharged() {
			t.Error("finished charging too early")
		}
		g.Tick(m)
		if p.Charging() || !p.CrossbowCharged() {
			t.Error("Quick Charge II did not finish at tick 15")
		}
		g.Stop(m)
		if p.Charging() || p.CrossbowCharged() || m.Target() != nil {
			t.Error("stopping the attack did not clear state")
		}
	})
}
