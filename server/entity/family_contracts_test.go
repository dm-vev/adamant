package entity

import (
	"slices"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/go-gl/mathgl/mgl64"
)

func TestS44GroundItemDelay(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}
		for _, delay := range []time.Duration{-1, 0, 1} {
			e := tx.AddEntity(NewItemPickupDelay(opts, item.NewStack(item.Diamond{}, 1), delay)).(*Ent)
			if delay == 0 {
				// A zero constructor delay selects the default half-second wait.
				e.SetItemPickupDelay(0)
			}
			b, ready := readyGroundItem(e)
			if ready != (delay == 0) || b == nil || b.Item().Empty() {
				t.Fatalf("delay %v returned ready=%v, stack=%v", delay, ready, b != nil)
			}
			e.Behaviour().(*ItemBehaviour).takeLoot(1)
			if _, ok := readyGroundItem(e); ok != ready {
				t.Errorf("emptying the stack changed readiness for delay %v", delay)
			}
		}
		if _, ok := readyGroundItem(tx.AddEntity(NewArrow(opts, nil))); ok {
			t.Error("arrow accepted as a ground item")
		}
	})
}

func TestS44DispenserMountsAndGolems(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}, SpawnFinalized: true}
		equip := tx.World().EntityRegistry().Config().EquipWithDispenser
		saddle := item.NewStack(item.Saddle{}, 1)
		strider := tx.AddEntity(NewStrider(opts)).(*strider)
		strider.b().age = -1
		if equip(tx, strider, saddle) {
			t.Error("saddled a baby strider")
		}
		strider.b().age = 0
		if !equip(tx, strider, saddle) || !strider.Saddled() || equip(tx, strider, saddle) {
			t.Error("adult strider should take exactly one saddle")
		}
		for _, spawn := range []func(world.EntitySpawnOpts) *world.EntityHandle{NewNautilus, NewZombieNautilus} {
			n := tx.AddEntity(spawn(opts)).(interface {
				saddleWearer
				Tame(world.Entity)
				SetAge(int)
			})
			if equip(tx, n, saddle) {
				t.Error("saddled an untamed nautilus")
			}
			n.Tame(strider)
			n.SetAge(-1)
			if equip(tx, n, saddle) {
				t.Error("saddled a baby nautilus")
			}
			n.SetAge(0)
			if !equip(tx, n, saddle) || !n.Saddled() || equip(tx, n, saddle) {
				t.Error("tamed nautilus should take exactly one saddle")
			}
		}
		// A drowned also has Saddled through oceanMob, but must use its gear slots.
		d := tx.AddEntity(NewDrowned(opts)).(*Drowned)
		d.b().canPickupLoot = true
		if !equip(tx, d, item.NewStack(item.Shield{}, 1)) || d.b().stack(slotOffhand).Empty() {
			t.Error("ordinary ocean equipment was intercepted")
		}
		snow := tx.AddEntity(NewSnowGolem(opts)).(*snowGolem)
		copper := tx.AddEntity(NewCopperGolem(opts)).(*CopperGolem)
		copper.SetAntenna(item.NewStack(block.Flower{Type: block.Poppy()}, 1))
		for _, e := range []world.Entity{snow, copper} {
			pos := cube.PosFromVec3(e.Position())
			if !shearWithDispenser(tx, e, pos) || shearWithDispenser(tx, e, pos) {
				t.Errorf("expected exactly one shear for %T", e)
			}
		}
		if snow.HasPumpkin() || !copper.Antenna().Empty() {
			t.Error("shearing left the pumpkin or poppy in place")
		}
	})
}

func TestS44VillagerSpawns(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		w := tx.World()
		r := vanilla.NewLegacyRandom(44)
		patrolSpawners.Store(w, new(int))
		defer patrolSpawners.Delete(w)
		patrolSpawnTick(tx, &r)
		countdown, _ := patrolSpawners.Load(w)
		if ticks := *countdown.(*int); ticks < 11999 || ticks > 13198 {
			t.Fatalf("patrol countdown %d outside the first interval", ticks)
		}
		before := r.State()
		patrolSpawnTick(tx, &r)
		if before != r.State() {
			t.Error("patrol cooldown consumed another random draw")
		}

		pos := cube.Pos{4, 64, 4}
		tx.SetBiome(pos, biome.SnowyPlains{})
		parent := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: pos.Vec3Middle()})).(*Villager)
		*tx.RegionRandom() = vanilla.NewLegacyRandom(4096)
		child, ok := w.EntityRegistry().Config().SpawnEggOffspring(tx, parent, nil).Entity(tx)
		if !ok {
			t.Fatal("villager egg produced no offspring")
		}
		v := child.(*Villager)
		v.FinalizeSpawn("breeding", nil)
		if v.Variant() != "minecraft:snow" || v.Age() != newbornAge || v.Position() != parent.Position() || v.Profession() != "minecraft:none" {
			t.Error("villager egg lost its biome, age, position or profession")
		}
	})
}

func TestS44ZombieMounts(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{4, 65, 4}, SpawnFinalized: true}
		chicken := tx.AddEntity(NewChicken(opts, ChickenBehaviourConfig{})).(*Chicken)
		rider := tx.AddEntity(NewZombifiedPiglin(opts)).(*ZombifiedPiglin)
		rideChickenJockey(tx, rider, nearbyChickenJockey)
		if rider.Riding() != chicken.H() || !chicken.removesWhenFarAway() {
			t.Error("nearby chicken was not marked and mounted")
		}
		other := tx.AddEntity(NewDrowned(opts)).(*Drowned)
		rideChickenJockey(tx, other, nearbyChickenJockey)
		if other.Riding() != nil {
			t.Fatal("occupied chicken accepted a second rider")
		}
		rideChickenJockey(tx, other, newChickenJockey)
		if other.Riding() == nil {
			t.Fatal("missing new chicken")
		}
		mount, ok := other.Riding().Entity(tx)
		if !ok || !mount.(*Chicken).removesWhenFarAway() {
			t.Error("new chicken was not marked as a jockey")
		}

		// Prepare the husk before AddEntity clears the spawn group.
		opts.Position[0] += 6
		group := &zombieSpawnGroupData{}
		opts.SpawnGroup = &world.EntitySpawnGroup{Data: group}
		h := NewHusk(opts)
		husk := h.WorldlessEntity(tx).(*Husk)
		r := vanilla.NewLegacyRandom(4096)
		blockPos := cube.PosFromVec3(opts.Position)
		tx.SetBlock(blockPos, block.Stone{}, nil)
		before := r.State()
		husk.finalizeHuskCamel("natural", &r)
		if group.triedToSpawnCamelHusk || r.State() != before {
			t.Error("blocked mount consumed the group's attempt")
		}
		tx.SetBlock(blockPos, nil, nil)
		husk.finalizeHuskCamel("natural", &r)
		front := tx.AddEntity(h).(*Husk)
		if !group.triedToSpawnCamelHusk || front.Riding() == nil || !front.state().ridingLinkPending {
			t.Fatal("husk did not take its front seat with a pending link")
		}
		e, _ := front.Riding().Entity(tx)
		seats := e.(*CamelHusk).b().passengers
		if seats[0] != h || seats[1] == nil {
			t.Fatal("incorrect camel husk seat order")
		}
		rear, _ := seats[1].Entity(tx)
		if p := rear.(*Parched); p.Riding() != e.H() || !p.state().ridingLinkPending {
			t.Error("parched lost its rear seat or pending link")
		}
	})
}

func TestS44ZombieGoalsAndSpawnGroup(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		group := world.EntitySpawnGroup{Data: &zombieSpawnGroupData{baby: true}}
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{4, 65, 4}, SpawnReason: "natural", SpawnGroup: &group}
		for _, spawn := range []func(world.EntitySpawnOpts) *world.EntityHandle{NewZombie, NewDrowned, NewZombifiedPiglin} {
			m := passiveTestMob(t, tx, spawn(opts))
			if !mobIsBaby(m.Self) {
				t.Errorf("%T lost the cohort baby flag", m.Self)
			}
			var g *zombieAttackGoal
			switch b := m.Behaviour().(type) {
			case *drownedBehaviour:
				b.registerDrownedGoals(m)
			case interface{ registerGoals(*Mob) }:
				b.registerGoals(m)
			}
			for i := range m.AI.Goals.Len() {
				goal, _ := m.AI.Goals.At(i)
				switch a := goal.(type) {
				case *zombieAttackGoal:
					g = a
				case *drownedAttackGoal:
					g = &a.zombieAttackGoal
				}
			}
			if g == nil {
				t.Fatalf("%T has no zombie attack goal", m.Self)
			}
			for range 2 {
				g.Start(m)
				for tick := 1; tick <= 5; tick++ {
					g.OnTick(m, g.meleeAttackGoal)
					if m.Aggressive() != (tick == 5) {
						t.Errorf("%T arm state at tick %d", m.Self, tick)
					}
				}
				g.Stop(m)
				if m.Aggressive() {
					t.Errorf("%T did not lower its arms", m.Self)
				}
			}
		}
	})
}

func TestS44CreakingCreditAndSight(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		owner := addDespawnPlayer(tx, 1)
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 2}}
		wolf := tx.AddEntity(NewWolf(opts, WolfBehaviourConfig{Tamed: true, OwnerUUID: owner.H().UUID().String()}))
		var state creakingState
		credited, ok := state.responsiblePlayer(AttackDamageSource{Attacker: wolf}, tx)
		if !ok || credited.H() != owner.H() || state.lastHurtByPlayerMemoryTime != 100 {
			t.Fatal("tamed wolf did not credit its owner")
		}
		state.lastHurtByPlayerMemoryTime = 17
		wild := tx.AddEntity(NewWolf(opts, WolfBehaviourConfig{}))
		state.responsiblePlayer(AttackDamageSource{Attacker: wild}, tx)
		if state.lastHurtByPlayerMemoryTime != 17 {
			t.Error("wild wolf changed player memory")
		}
		from, to := mgl64.Vec3{1.5, 65.5, 2.5}, mgl64.Vec3{5.5, 65.5, 2.5}
		if !creakingSightClear(tx, from, to) {
			t.Fatal("air blocked a loaded sight line")
		}
		if creakingSightClear(tx, from, mgl64.Vec3{50, 65.5, 2.5}) || tx.ChunkLoaded(world.ChunkPos{3, 0}) {
			t.Error("sight test accepted or loaded an ungenerated column")
		}
		p := cube.Pos{3, 65, 2}
		tx.SetBlock(p, block.Stone{}, nil)
		if creakingSightClear(tx, from, to) || !boxCollides(tx, cube.Box(0, 0, 0, 1, 1, 1).Translate(p.Vec3())) {
			t.Error("solid block did not obstruct vision and teleportation")
		}
	})
}

func TestS44ProjectileAndCloud(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}}
		b := tx.AddEntity(NewBreeze(opts)).(*breeze)
		arrow := tx.AddEntity(NewArrow(opts, addDespawnPlayer(tx, 4))).(*Ent)
		p := arrow.Behaviour().(interface{ projectileBehaviour() *ProjectileBehaviour }).projectileBehaviour()
		p.leftOwner = true
		v := mgl64.Vec3{1, 2, 3}
		if !b.DeflectProjectile(arrow, &Movement{e: arrow}, v) || p.Owner() != b.H() || p.leftOwner || arrow.Velocity() != v.Mul(-1) {
			t.Error("deflection lost ownership, grace period or velocity")
		}
		r := vanilla.NewLegacyRandom(44)
		want := r
		for range 6 {
			want.NextDouble()
		}
		if got := shootVelocity(&r, mgl64.Vec3{0, 0, 3}, 2, 0); got != (mgl64.Vec3{0, 0, 2}) || r.State() != want.State() {
			t.Error("zero-spread shot changed velocity or skipped random draws")
		}
		effects := []effect.Effect{effect.New(effect.Speed, 1, 8*time.Second)}
		cloud := tx.AddEntity(newCreeperCloud(opts.Position, effects)).(*Ent)
		c := cloud.Behaviour().(*AreaEffectCloudBehaviour).conf
		if cloud.Position() != opts.Position || c.Radius != 2.5 || c.RadiusUseGrowth != -.5 || c.RadiusTickGrowth != -2.5/300 {
			t.Error("incorrect creeper cloud position or radius")
		}
		if c.Duration != 15*time.Second || c.WaitTime != time.Second/2 || c.ReapplicationDelay != time.Second || c.DurationScale != .25 {
			t.Error("incorrect creeper cloud timing")
		}
		if len(c.Effects) != 1 || c.Effects[0].Type() != effect.Speed {
			t.Error("missing creeper cloud effect")
		}
	})
}

func TestFamilyContractsShulkerBulletFixedDamage(t *testing.T) {
	passiveTestWorld(t, func(tx *world.Tx) {
		for i, speed := range []float64{0.25, 1, 3} {
			// Separate lanes give each shot a fresh target without damage cooldown.
			pos := mgl64.Vec3{6.5, 70, 2.5 + 4*float64(i)}
			target := tx.AddEntity(NewShulker(world.EntitySpawnOpts{Position: pos}, ShulkerBehaviourConfig{Peek: 100})).(*Shulker)
			before := target.Health()
			// Leave the bullet unguided and offset its first gravity step so
			// the horizontal speed is exactly the speed at impact.
			h := NewShulkerBullet(world.EntitySpawnOpts{
				Position: pos.Add(mgl64.Vec3{-1, .5, 0}),
				Velocity: mgl64.Vec3{speed, .04, 0},
			}, nil, nil)
			bullet := tx.AddEntity(h).(*shulkerBullet)
			bullet.Tick(tx, 1)
			if damage := before - target.Health(); damage != 4 {
				t.Errorf("speed %g dealt %g damage, want 4", speed, damage)
			}
			effects := target.Effects()
			if len(effects) != 1 || effects[0].Type() != effect.Levitation || effects[0].Level() != 1 || effects[0].Duration() != 10*time.Second {
				t.Errorf("speed %g did not apply Levitation I for ten seconds", speed)
			}
			bullet.Tick(tx, 2)
			if _, alive := h.Entity(tx); alive {
				t.Errorf("speed %g left the bullet in the world after impact", speed)
			}
		}
	})
}

func TestS44SharedMobState(t *testing.T) {
	const id = "bbbbbbbb-0000-1111-aaaa-123456789012"
	parts := uuidIntArray(id)
	if !slices.Equal(parts, golemUUIDNBT(id)) || golemUUIDString(parts) != id || uuidString([4]int32(parts)) != id {
		t.Error("binary UUID did not round trip")
	}
	if golemUUIDString(id) != id || uuidString(id) != "" || golemUUIDString([4]int32(parts)) != "" {
		t.Error("anger and general UUID encodings lost their distinct input formats")
	}
	tags := map[string]any{"Health": float32(8), "MaxHealth": float32(20), "Old": byte(1)}
	tags = mergeNativeMobExtraState(tags, map[string]any{"Health": float32(0), "New": byte(0)})
	state := mobStateWithFallback(tags, [2]string{"Old", "New"})
	h, maxHP, set := animalHealth(state, false)
	if !set || h != 0 || maxHP != 20 || state["Old"] != nil || state["New"] != byte(0) || tags["Old"] != byte(1) {
		t.Error("explicit zeros, root fallback or alias precedence changed")
	}
	for _, typ := range []world.EntityType{entityDrownedType, entityGuardianType, entityElderGuardianType} {
		var d world.EntityData
		typ.DecodeNBT(map[string]any{"Health": float32(7), "Air": int16(88), "IsBaby": byte(1)}, &d)
		mob := typ.Open(nil, nil, &d).(interface {
			Health() float64
			AirSupply() int
		})
		out := typ.EncodeNBT(&d)
		if mob.Health() != 7 || mob.AirSupply() != 88 || out["Health"] != float32(7) || out["Air"] != int16(88) {
			t.Errorf("ocean state round trip for %v", typ.EncodeEntity())
		}
		if drowned, ok := mob.(*Drowned); ok && (!drowned.Baby() || typ.BBox(drowned).Height() != .98) {
			t.Error("drowned baby dimensions were lost")
		}
	}
	var d world.EntityData
	SulfurCubeBehaviourConfig{Age: newbornAge, Size: 1}.Apply(&d)
	if !SulfurCubeType.Open(nil, nil, &d).(*SulfurCube).Baby() {
		t.Error("split sulfur cube should be a baby")
	}
}
