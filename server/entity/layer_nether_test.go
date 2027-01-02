package entity

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func s27World(t *testing.T) *world.World {
	t.Helper()
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	return w
}

type s27CustomWither struct{ round3PlayerType }

func (s27CustomWither) EncodeEntity() string { return "minecraft:wither" }

func TestS27PiglinWitherTargets(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		p := tx.AddEntity(NewPiglin(opts)).(*Piglin)
		brute := tx.AddEntity(NewPiglinBrute(opts)).(*PiglinBrute)
		custom := tx.AddEntity(opts.New(s27CustomWither{}, round3NoopConfig{}))
		boss := tx.AddEntity(NewWither(opts))
		skeleton := tx.AddEntity(NewWitherSkeleton(opts))
		for _, m := range []*Mob{p.p().ai.Mob(p.Ent, p), brute.p().ai.Mob(brute.Ent, brute)} {
			for _, target := range []world.Entity{boss, skeleton} {
				// The closer entity shares the boss ID but is a different type.
				m.brain().set(memNearestVisibleLivingEntities, &nearestVisibleLiving{
					entities: []*world.EntityHandle{custom.H(), target.H()},
					seen:     map[*world.EntityHandle]bool{custom.H(): true, target.H(): true},
				})
				if m.Self == p {
					piglinSpecificSensor{}.doTick(m, m.brain())
				} else {
					piglinBruteSpecificSensor{}.doTick(m, m.brain())
				}
				if got := m.brain().entity(m, memNearestVisibleNemesis); got == nil || got.H() != target.H() {
					t.Errorf("%T saw %T as nemesis, want %T", m.Self, got, target)
				}
			}
		}
	})
}

func TestS27PiglinCrossbow(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		p := tx.AddEntity(NewPiglin(opts)).(*Piglin)
		s := p.p()
		m := s.ai.Mob(p.Ent, p)
		opts.Position[0] += 4
		s.br.setEntity(memAttackTarget, tx.AddEntity(NewHoglin(opts)))
		for level, draw := range []int{25, 20, 15, 10} {
			s.main = item.NewStack(item.Crossbow{}, 1)
			if level > 0 {
				s.main = s.main.WithEnchantments(item.NewEnchantment(enchantment.QuickCharge, level))
			}
			*m.Random() = vanilla.NewLegacyRandom(27)
			rng := *m.Random()
			wait := 20 + int(rng.NextInt(20))
			attack := newCrossbowAttack(s)
			attack.tick(m, 0)
			for i := 1; i <= draw; i++ {
				if !p.Charging() || p.CrossbowCharged() {
					t.Fatalf("Quick Charge %d stopped drawing before tick %d", level, i)
				}
				attack.tick(m, int64(i))
			}
			if p.Charging() || !p.CrossbowCharged() || m.Random().State() != rng.State() {
				t.Fatalf("Quick Charge %d did not load and sample its delay after %d ticks", level, draw)
			}
			for i := 1; i <= wait; i++ {
				attack.tick(m, int64(draw+i))
				if !p.CrossbowCharged() {
					t.Fatalf("Quick Charge %d fired early at delay %d/%d", level, i, wait)
				}
			}
			attack.tick(m, int64(draw+wait+1))
			arrows := 0
			for e := range tx.Entities() {
				if e.H().Type().EncodeEntity() == "minecraft:arrow" {
					arrows++
				}
			}
			if arrows != level+1 || p.CrossbowCharged() || p.Charging() {
				t.Fatalf("Quick Charge %d fired incorrectly, %d arrows in world", level, arrows)
			}
		}
	})
}

func TestS27PiglinBarterAndHoglinFood(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		p := tx.AddEntity(NewPiglin(opts)).(*Piglin)
		m := p.p().ai.Mob(p.Ent, p)
		h := tx.AddEntity(NewHoglin(opts)).(*hoglin)
		if !h.breedingFood(item.NewStack(block.Fungus{}, 1)) || h.breedingFood(item.NewStack(block.Fungus{Warped: true}, 1)) {
			t.Error("hoglin food must include crimson fungus and exclude warped fungus")
		}
		if !piglinLovedItem(item.NewStack(block.Gold{}, 1)) || piglinLovedItem(item.Stack{}) {
			t.Error("piglin loved-item tag did not distinguish gold blocks from empty stacks")
		}
		gold := item.NewStack(item.GoldIngot{}, 2)
		delayed := tx.AddEntity(NewItemPickupDelay(opts, gold, time.Second))
		var stack item.Stack
		if _, ok := pickableItem(delayed); ok || !itemEntityStackOf(delayed, &stack) || !stack.Equal(gold) {
			t.Error("piglin must recognise delayed gold before it can pick it up")
		}
		piglinThrowItemsTowards(m, []item.Stack{{}, item.NewStack(item.Diamond{}, 1)}, opts.Position.Add(mgl64.Vec3{3, -1, 4}))
		const factor = float64(float32(.3))
		wantPos := mgl64.Vec3{.5, m.EyeY() - factor, .5}
		wantVel := mgl64.Vec3{3, 0, 4}.Normalize().Mul(factor)
		count := 0
		for e := range tx.Entities() {
			if e.H().Type() != ItemType || e.H() == delayed.H() {
				continue
			}
			count++
			if e.Position() != wantPos || e.(*Ent).Velocity() != wantVel {
				t.Errorf("barter throw position/velocity = %v/%v, want %v/%v", e.Position(), e.(*Ent).Velocity(), wantPos, wantVel)
			}
		}
		if count != 1 {
			t.Errorf("threw %d stacks, want one", count)
		}
	})
}

func TestS27NewbornsAndGhastGrowth(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, Rotation: cube.Rotation{70, 10}, SpawnFinalized: true}
		for _, spawn := range []func(world.EntitySpawnOpts) *world.EntityHandle{NewHoglin, NewStrider, NewAxolotl} {
			parent := tx.AddEntity(spawn(opts)).(breeder)
			mate := tx.AddEntity(spawn(opts)).(breeder)
			child := tx.AddEntity(parent.breedOffspring(tx, mate)).(breeder)
			if child.H().SpawnReason() != "BREEDING" || child.Position() != opts.Position || child.Rotation() != (cube.Rotation{}) || *child.ageTicks() != -24000 {
				t.Errorf("%T born at %v, rotation %v, age %d, reason %q", child, child.Position(), child.Rotation(), *child.ageTicks(), child.H().SpawnReason())
			}
		}
		h := tx.AddEntity(NewHappyGhast(opts)).(*HappyGhast)
		h.FinalizeSpawn("breeding", nil)
		if h.AgeTicks() != -24000 {
			t.Error("ghastling must start with twenty minutes of growth left")
		}
		h.SetAge(10)
		if h.AgeTicks() != 0 || h.Baby() {
			t.Error("adult happy ghast must have age zero")
		}
		b := h.state()
		b.still = 1
		m := b.ai.Mob(h.Ent, h)
		for _, tc := range []struct{ yaw, want float64 }{{-135, -90}, {-45, 0}, {44.99, 0}, {45, 90}, {405, 450}} {
			m.SetYaw(tc.yaw)
			happyGhastLookControl{b}.tick(m)
			if m.Yaw() != tc.want || m.AI.headYaw != tc.want {
				t.Errorf("yaw %g snapped to %g/%g, want %g", tc.yaw, m.Yaw(), m.AI.headYaw, tc.want)
			}
		}
	})
}

type s27EquipSounds struct {
	world.NopHandler
	saddle   sound.Custom
	unsaddle sound.Event
}

func (r *s27EquipSounds) HandleSound(_ *world.Context, s world.Sound, _ mgl64.Vec3) {
	switch s := s.(type) {
	case sound.Custom:
		if s.Name == "entity.strider.saddle" {
			r.saddle = s
		}
	case sound.Event:
		if s.Name == "unsaddle" {
			r.unsaddle = s
		}
	}
}

func TestS27StriderAndNautilusSaddles(t *testing.T) {
	w := s27World(t)
	r := &s27EquipSounds{}
	w.Handle(r)
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		s := tx.AddEntity(NewStrider(opts)).(*strider)
		u := &stubOffhandUser{Entity: tx.AddEntity(opts.New(round3PlayerType{}, round3NoopConfig{})), main: item.NewStack(item.Saddle{}, 1)}
		ctx := &item.UseContext{}
		if !s.Interact(tx, u, ctx) || !s.Saddled() || ctx.CountSub != 1 || r.saddle.Volume != 1 || r.saddle.Pitch != 1 {
			t.Error("strider saddle must consume one item and play the equip sound at unit volume and pitch")
		}
		n := tx.AddEntity(NewNautilus(opts)).(*nautilus)
		n.b().saddle = true
		if !n.shearSaddle(tx, u) || n.Saddled() || r.unsaddle.Entity != "minecraft:nautilus" || n.shearSaddle(tx, u) {
			t.Error("expected one nautilus unsaddle event")
		}
		count := 0
		for e := range tx.Entities() {
			if e.H().Type() == ItemType {
				count++
				stack := e.(*Ent).Behaviour().(*ItemBehaviour).Item()
				if !stack.Equal(u.main) || e.Position() != opts.Position.Add(mgl64.Vec3{0, .925, 0}) {
					t.Errorf("expected the saddle to drop at the nautilus seat, got %v at %v", stack, e.Position())
				}
			}
		}
		if count != 1 {
			t.Errorf("nautilus dropped %d items, want one", count)
		}
	})
}

func TestS27NetherGrowthNBT(t *testing.T) {
	for _, typ := range []world.EntityType{hoglinType, entityStriderType, entityHappyGhastType} {
		t.Run(typ.EncodeEntity(), func(t *testing.T) {
			// The root Age is the actor's lifetime. The species' signed
			// growth timer and love data live together in extra state.
			state := map[string]any{
				"Age": int32(-920), "ForcedAge": int32(260), "AgeLocked": byte(1),
				"InLove": int32(117), "LoveCause": []int32{1, 2, 3, 4},
			}
			wire := binaryNBT(t, map[string]any{"Age": int16(31), "adamant:state": state})
			var d world.EntityData
			typ.DecodeNBT(wire, &d)
			// No retained tags, so all fields must be written from live state.
			binaryNBTCase{typ: typ, state: state}.checkTags(t, binaryNBT(t, typ.EncodeNBT(&d)))
		})
	}
}

func TestS27StriderBoostParity(t *testing.T) {
	for _, seed := range []int64{1, 27, 314159} {
		r := vanilla.NewLegacyRandom(seed)
		ref := r
		var s striderState
		var pig itemBasedSteering
		for range 2 {
			if s.startBoost(&r) != pig.boost(&ref) || s.steering != pig || r.State() != ref.State() {
				t.Fatalf("seed %d: boost start or repeat changed duration or random draws", seed)
			}
		}
		for tick := 1; tick <= pig.boostTimeTotal+3; tick++ {
			pig.tickBoost()
			if got, want := s.tickBoost(), pig.boostFactor(); got != want || s.steering != pig {
				t.Fatalf("seed %d at tick %d: boost %v, want %v", seed, tick, got, want)
			}
		}
	}
}

func TestS27StriderLavaGoal(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		s := tx.AddEntity(NewStrider(opts)).(*strider)
		m := s.b().ai.Mob(s.Ent, s)
		m.AI.start(m)
		// Two equally distant pools, with the earlier candidate obstructed.
		for _, pos := range []cube.Pos{{0, 64, 2}, {0, 64, -2}, {2, 64, 0}, {1, 66, 0}} {
			tx.SetLiquid(pos, block.Lava{Depth: 8})
		}
		tx.SetBlock(cube.Pos{0, 65, 2}, block.Stone{}, &world.SetOpts{DisableBlockUpdates: true})
		var goal striderGoToLavaGoal
		old := moveToBlock{targetBlock: true, recalcInterval: 20}
		*m.Random() = vanilla.NewLegacyRandom(27)
		if !old.canUse(m, 8, 2, goal.valid) {
			t.Fatal("reference search did not find lava")
		}
		old.start(m, 1)
		want := m.Random().State()
		*m.Random() = vanilla.NewLegacyRandom(27)
		if !goal.CanUse(m) || goal.pos != old.pos || goal.nextStartTick != old.nextStartTick {
			t.Fatalf("lava target and delay = %v/%d, want %v/%d", goal.pos, goal.nextStartTick, old.pos, old.nextStartTick)
		}
		goal.Start(m)
		if m.Random().State() != want || !goal.CanContinueToUse(m) {
			t.Fatal("start changed random draws or abandoned valid lava")
		}
		for range 20 {
			goal.Tick(m)
		}
		if goal.tryTicks != 20 {
			t.Error("failed to track time away from lava")
		}
		m.data.Pos = goal.pos.Vec3Centre()
		goal.Tick(m)
		if goal.tryTicks != 19 {
			t.Error("goal did not recognise the lava block as the destination")
		}
		m.AI.lavaHeight = .25
		if goal.CanUse(m) || goal.CanContinueToUse(m) || goal.nextStartTick != old.nextStartTick {
			t.Error("lava contact must suspend the search and its cooldown")
		}
	})
}

func TestS27GhastSweptClearance(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		g := tx.AddEntity(NewGhast(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 70, .5}})).(*ghast)
		m := g.state().ai.Mob(g.Ent, g)
		travel := mgl64.Vec3{-10, 0, 0}
		if !ghastCanReach(m, travel, true) {
			t.Fatal("open flight path was rejected")
		}
		// The obstruction is in the middle, outside both endpoint boxes.
		obstacle := cube.Pos{-5, 71, 0}
		tx.SetBlock(obstacle, block.Stone{}, nil)
		if ghastCanReach(m, travel, false) {
			t.Error("ghast passed through an intermediate block")
		}
		tx.SetBlock(obstacle, nil, nil)
		tx.SetBlock(cube.Pos{-13, 71, 0}, block.Stone{}, nil)
		if ghastCanReach(m, travel, true) || !ghastCanReach(m, travel, false) {
			t.Error("extra block of clearance should apply only to careful flight")
		}
	})
}

type s27GrowthViewer struct {
	world.NopViewer
	watch  *world.EntityHandle
	ages   []int
	events []string
}

func (v *s27GrowthViewer) ViewEntityState(e world.Entity) {
	if e.H() != v.watch {
		return
	}
	if a, ok := e.(ageable); ok {
		v.ages = append(v.ages, *a.ageTicks())
		v.events = append(v.events, "state")
	}
}

func (v *s27GrowthViewer) ViewEntityAction(e world.Entity, action world.EntityAction) {
	if _, ok := action.(LoveHeartsAction); ok && e.H() == v.watch {
		v.events = append(v.events, "hearts")
	}
}

func TestS27GrowthBroadcasts(t *testing.T) {
	w := s27World(t)
	mustDo(t, w, func(tx *world.Tx) {
		v := &s27GrowthViewer{}
		pos := mgl64.Vec3{.5, 65, .5}
		loader := world.NewLoader(1, w, v)
		defer loader.Close(tx)
		loader.Move(tx, pos)
		loader.Load(tx, 9)
		h := tx.AddEntity(NewHappyGhast(world.EntitySpawnOpts{Position: pos})).(*HappyGhast)
		v.watch = h.H()
		for _, age := range []int{0, -20, -1, 0, 1, 0, -10} {
			setMobAge(h, age)
		}
		if len(v.ages) != 3 || v.ages[0] != -20 || v.ages[1] != 0 || v.ages[2] != -10 {
			t.Errorf("viewer saw ages %v, expected only transitions at -20, 0 and -10", v.ages)
		}
	})
}
