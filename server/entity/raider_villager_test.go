package entity

import (
	"fmt"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type villageOmen struct {
	world.Entity
	pos cube.Pos
}

func (o villageOmen) RaidOmenPosition() cube.Pos { return o.pos }
func (villageOmen) RaidOmenLevel() int           { return 1 }

func startVillageRaid(t *testing.T, tx *world.Tx) *world.Raid {
	t.Helper()
	home := cube.Pos{2, 64, 2}
	tx.SetBlock(home.Side(cube.FaceSouth), block.Bed{Facing: cube.North}, nil)
	tx.SetBlock(home, block.Bed{Facing: cube.North, Head: true}, nil)
	v := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: home.Vec3Middle()}))
	tx.POIs().Claim(home, v.H().UUID())
	if !tx.Raids().TryApplyRaidOmen(villageOmen{v, home}) {
		t.Error("failed to start raid at claimed home")
		return nil
	}
	raid := tx.Raids().At(home)
	if raid == nil {
		t.Error("raid missing at claimed home")
	}
	return raid
}

type raidBarViewerType struct{ fakeBossBarType }

func (v raidBarViewerType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &raidBarViewer{fakeBossBarViewer: v.fakeBossBarType.Open(tx, h, d).(*fakeBossBarViewer)}
}

type raidBarViewer struct {
	*fakeBossBarViewer
	bar bossbar.BossBar
}

func (v *raidBarViewer) SendBossBar(bar bossbar.BossBar) {
	v.bar = bar
	v.sent++
}

// Exercise the world's wave scheduler with the production raid spawner.
// Advance only the raid clock so the villagers and raiders cannot fight.
func TestS36RaidWavesAndBossBar(t *testing.T) {
	w := villagerLayerWorld(t)
	w.SetDifficulty(world.DifficultyNormal)
	mustDo(t, w, func(tx *world.Tx) {
		raid := startVillageRaid(t, tx)
		if raid == nil {
			return
		}
		// At the end of the countdown the wave spawns above the centre.
		tx.SetBlock(raid.Center().Add(cube.Pos{0, 3, 0}), block.Stone{}, nil)
		opts := world.EntitySpawnOpts{Position: raid.Center().Vec3Middle()}
		viewer := tx.AddEntity(opts.New(raidBarViewerType{}, fakeBossBarConfig{})).(*raidBarViewer)
		id := fmt.Sprintf("raid:%d", raid.ID())
		type member interface {
			Living
			RaidID() int64
			RaidWave() int
			IsRaidLeader() bool
			CloseIn(*world.Tx) error
		}
		for wave := 1; wave <= 4; wave++ {
			for range 300 {
				tx.Raids().Tick()
			}
			if _, ok := tx.Raids().Leader(raid, wave); ok {
				t.Errorf("wave %d started before the countdown ended", wave)
			}
			tx.Raids().Tick()
			leader, _ := tx.Raids().Leader(raid, wave)
			captain, ok := leader.(*Pillager)
			if !ok || !captain.IsCaptain() || !captain.IsRaidLeader() || !raid.Contains(captain) {
				t.Errorf("wave %d missing its banner-bearing pillager captain", wave)
				return
			}
			var members []member
			var total float64
			witches := 0
			for e := range tx.Entities() {
				if !isRaiderEntity(e) {
					continue
				}
				r := e.(member)
				if !raid.Contains(e) || r.RaidID() != raid.ID() || r.RaidWave() != wave || r.IsRaidLeader() != (e.H() == captain.H()) {
					t.Errorf("wrong membership for %T in wave %d", e, wave)
				}
				if _, ok := e.(*witch); ok {
					witches++
				}
				total += r.MaxHealth()
				members = append(members, r)
			}
			if wave == 4 && witches != 3 {
				t.Errorf("wave 4 has %d witches, want 3", witches)
			}
			if viewer.bar.ID() != id || viewer.bar.Text().Legacy() != "Raid" || viewer.bar.HealthPercentage() != 1 {
				t.Errorf("missing full raid bar for wave %d", wave)
			}
			sent := viewer.sent
			captain.Hurt(6, StarvationDamageSource{})
			tx.Raids().Tick()
			tx.Raids().Tick()
			if viewer.sent != sent+1 || viewer.bar.ID() != id || viewer.bar.HealthPercentage() != (total-6)/total {
				t.Errorf("wave %d expected one bar update at %g, got %d at %g", wave, (total-6)/total, viewer.sent-sent, viewer.bar.HealthPercentage())
			}
			captain.Heal(6, nil)
			for _, r := range members {
				if err := r.CloseIn(tx); err != nil || raid.Contains(r) {
					t.Errorf("wave %d failed to release %T", wave, r)
				}
			}
			if _, ok := tx.Raids().Leader(raid, wave); ok {
				t.Errorf("wave %d retained its removed leader", wave)
			}
		}
	})
}

func TestS36RaidParticipation(t *testing.T) {
	w := villagerLayerWorld(t)
	w.SetDifficulty(world.DifficultyNormal)
	mustDo(t, w, func(tx *world.Tx) {
		raid := startVillageRaid(t, tx)
		if raid == nil {
			return
		}
		opts := world.EntitySpawnOpts{Position: raid.Center().Vec3Middle()}
		p := tx.AddEntity(NewPillager(opts)).(*Pillager)
		p.state().joinRaid(p.Ent, tx)
		wild := tx.AddEntity(NewWitch(opts)).(*witch)
		wild.behaviour().joinRaid(wild.Ent, tx)
		vx := tx.AddEntity(NewVex(opts)).(*vex)
		vx.state().joinRaid(vx.Ent, tx)
		if !raid.Contains(p) || p.RaidID() != raid.ID() || raid.Contains(wild) || raid.Contains(vx) {
			t.Error("only the pillager should join by proximity")
		}
		member := tx.AddEntity(newRaidSpawner(opts, "minecraft:witch", raid.ID(), 3, false)).(*witch)
		member.behaviour().joinRaid(member.Ent, tx)
		m, _ := mobOf(member)
		if !raid.Contains(member) || member.RaidWave() != 3 || raiderOf(m).activeRaid(m) != raid || member.behaviour().removeWhenFarAway(m, 20000) {
			t.Error("witch lost its assigned wave or raid persistence")
		}
		if err := member.CloseIn(tx); err != nil || raid.Contains(member) {
			t.Error("removed witch still belongs to the raid")
		}
	})
}

func TestS36PatrolSpawnAndPanic(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		r := vanilla.NewLegacyRandom(75)
		for i := range 2 {
			pos := cube.Pos{2 + i, 64, 2}
			tx.SetBlock(pos.Side(cube.FaceDown), block.Stone{}, nil)
			if !spawnPatrolMember(tx, pos, i == 0, &r) {
				t.Error("patrol member did not spawn")
				return
			}
		}
		var leader *Pillager
		count := 0
		for e := range tx.Entities() {
			p, ok := e.(*Pillager)
			if !ok {
				continue
			}
			count++
			m, _ := mobOf(p)
			first := p.Position()[0] == 2
			if first {
				leader = p
			}
			if p.IsCaptain() != first || p.state().hasPatrolTarget != first || p.state().removeWhenFarAway(m, 128*128) || !p.state().removeWhenFarAway(m, 128*128+1) {
				t.Errorf("wrong captain, target or patrol persistence for pillager at %v", p.Position())
			}
		}
		if leader == nil || count != 2 {
			t.Errorf("expected two pillagers including the leader, got %d", count)
			return
		}
		for _, distance := range []float64{15, 15.01} {
			v := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: leader.Position().Add(mgl64.Vec3{distance, 0, 0})})).(*Villager)
			m, _ := mobOf(v)
			br := m.brain()
			h := leader.H()
			br.set(memNearestVisibleLivingEntities, &nearestVisibleLiving{entities: []*world.EntityHandle{h}, seen: map[*world.EntityHandle]bool{h: true}})
			villagerHostilesSensor{}.doTick(m, br)
			newVillagerPanicTrigger(v.behaviour()).tryStart(m, 1)
			if v.Panicking() != (distance == 15) {
				t.Errorf("villager panic at distance %g = %t", distance, v.Panicking())
			}
		}
	})
}

func TestS36PillagerFiresAfterCharge(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		p := tx.AddEntity(NewPillager(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}})).(*Pillager)
		p.SetHeldItems(item.NewStack(item.Crossbow{}, 1), item.Stack{})
		m, _ := mobOf(p)
		m.SetTarget(tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{5, 64, 2}})))
		g := &rangedCrossbowAttackGoal{attackRadiusSqr: 64, seeTime: 4}
		g.Tick(m)
		for range 24 {
			g.Tick(m)
		}
		if !p.Charging() || p.CrossbowCharged() {
			t.Error("crossbow charged before tick 25")
		}
		g.Tick(m)
		if !p.CrossbowCharged() || p.Charging() || g.attackDelay < 20 || g.attackDelay > 39 {
			t.Error("missing charged state or incorrect delay")
			return
		}
		for range g.attackDelay {
			g.Tick(m)
		}
		if !p.CrossbowCharged() {
			t.Error("crossbow fired before the ready tick")
		}
		g.Tick(m)
		arrows := 0
		for e := range tx.Entities() {
			if e.H().Type().EncodeEntity() == "minecraft:arrow" {
				arrows++
			}
		}
		if p.CrossbowCharged() || p.Charging() || arrows != 1 {
			t.Errorf("crossbow failed to discharge one arrow, got %d", arrows)
		}
	})
}

func TestS36EvokerSpellsAndVexes(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		e := tx.AddEntity(NewEvoker(world.EntitySpawnOpts{Position: mgl64.Vec3{4, 64, 4}})).(*evoker)
		m, _ := mobOf(e)
		s := tx.AddEntity(NewSheep(world.EntitySpawnOpts{Position: mgl64.Vec3{7, 64, 4}})).(*Sheep)
		s.behaviour().color = sheepColor("blue")
		g := &evokerWololoSpellGoal{spellUseGoal{warmupDelay: 2}}
		if !g.CanUse(m) || e.state().wololoTarget != s.H() {
			t.Error("idle evoker did not choose the blue sheep")
			return
		}
		g.Tick(m)
		if s.behaviour().color != sheepColor("blue") {
			t.Error("sheep changed during warmup")
		}
		g.Tick(m)
		g.Stop(m)
		if s.behaviour().color != sheepColor("red") || e.state().wololoTarget != nil {
			t.Error("wololo did not recolour and release its target")
		}
		evokerSummonVexes(m)
		count := 0
		for other := range tx.Entities() {
			v, ok := other.(*vex)
			if !ok {
				continue
			}
			count++
			b := v.state()
			if !alliedTo(m, v) || b.vexOwner != e.H() || !b.vexHasBound || b.vexBound != cube.PosFromVec3(v.Position()) || !b.vexLimitedLife || b.vexLifeTicks < 600 || b.vexLifeTicks >= 2400 {
				t.Error("incorrect summoned vex ownership, bounds or lifetime")
			}
			vm, _ := mobOf(v)
			health := v.Health()
			b.vexLifeTicks = 1
			b.tickVexLife(vm)
			if v.Health() != health-1 || b.vexLifeTicks != 20 {
				t.Error("expired vex did not start starving")
			}
		}
		if count != 3 {
			t.Errorf("summoned %d vexes, want 3", count)
		}
	})
}

func TestS36RavagerRoar(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		r := tx.AddEntity(NewRavager(world.EntitySpawnOpts{Position: mgl64.Vec3{4, 64, 4}})).(*ravager)
		p := tx.AddEntity(NewPillager(world.EntitySpawnOpts{Position: mgl64.Vec3{6, 64, 4}})).(*Pillager)
		v := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 4}})).(*Villager)
		m, _ := mobOf(r)
		b := r.state()
		b.ravagerStun = 1
		b.tickRavager(m)
		if r.Stunned() || !r.Roaring() || !b.blind() || !b.immobile() {
			t.Error("stun did not transition to a roar")
		}
		for range 9 {
			b.tickRavager(m)
		}
		if v.Health() != v.MaxHealth() {
			t.Error("roar damaged the villager early")
		}
		b.tickRavager(m)
		if v.Health() != v.MaxHealth()-6 || p.Health() != p.MaxHealth() || p.Velocity()[0] <= 0 || v.Velocity()[0] >= 0 {
			t.Error("roar should knock both mobs back but spare the pillager from damage")
		}
	})
}

func TestS36ZombieVillagerMerchantMemory(t *testing.T) {
	const target = "00000000-0000-4000-8000-000000000036"
	want := MerchantOffer{
		Input: item.NewStack(item.Emerald{}, 4), SecondaryInput: item.NewStack(item.Wheat{}, 3),
		Output: item.NewStack(item.Bread{}, 5), Uses: 2, MaxUses: 9, XP: 3, Demand: 1,
		SpecialPrice: -1, PriceMultiplier: .125, RewardXP: true, Tier: 2,
	}
	w := villagerLayerWorld(t)
	w.SetDifficulty(world.DifficultyHard)
	var saved map[string]any
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{4, 64, 4}}
		c := villagerBehaviourConfig{
			Age: -42, Profession: "minecraft:farmer", Type: "minecraft:savanna", Level: 3, XP: 82,
			Offers: []MerchantOffer{want}, Gossips: []villagerGossip{{target, "trading", 12}}, LastGossipDecay: 12345,
		}
		v := tx.AddEntity(opts.New(entityVillagerType, c)).(*Villager)
		before := v.behaviour()
		r := vanilla.NewLegacyRandom(36)
		zombifyVillager(tx, v, &r)
		// Neither the live trades nor the gossip map should be retained.
		before.offers[0].Uses++
		before.gossips[target]["trading"]++
		for e := range tx.Entities() {
			if z, ok := e.(*ZombieVillager); ok {
				z.state().cureTicks = 1
				saved = zombieVillagerType.EncodeNBT(z.data)
				return
			}
		}
	})
	if saved == nil {
		t.Fatal("no zombie villager to save")
	}
	wire := villagerArchNBT(t, saved)
	// A Java template may keep part of the data at the root. The
	// extension still takes priority for fields that appear in both.
	extra := wire["adamant:state"].(map[string]any)
	wire["VillagerData"], wire["Xp"] = extra["VillagerData"], int32(1)
	delete(extra, "VillagerData")
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{4, 64, 4}}
		z := tx.AddEntity(opts.New(zombieVillagerType, canonicalNBTConfig{typeOf: zombieVillagerType, data: wire})).(*ZombieVillager)
		if !z.state().baby || !z.tickCure(tx) {
			t.Error("saved baby zombie villager did not finish its cure")
			return
		}
		for e := range tx.Entities() {
			if v, ok := e.(*Villager); ok {
				b := v.behaviour()
				if !b.finalized || v.Age() != -42 || v.Profession() != "minecraft:farmer" || v.Variant() != "minecraft:savanna" || v.MerchantLevel() != 3 || v.MerchantXP() != 82 {
					t.Error("lost villager identity or career on cure")
				}
				if b.lastGossipDecay != 12345 || b.gossips[target]["trading"] != 12 {
					t.Error("lost reputation or decay time on cure")
				}
				if !b.offersGenerated || len(b.offers) != 1 {
					t.Error("lost generated trades on cure")
					return
				}
				checkMerchantOfferNBT(t, b.offers[0], want)
				return
			}
		}
		t.Error("missing cured villager")
	})
}
