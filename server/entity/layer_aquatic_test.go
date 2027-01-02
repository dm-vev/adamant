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

func TestS27DolphinItemContact(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		at := cube.Pos{0, 65, 0}
		tx.SetLiquid(at, block.Water{Depth: 8})
		opts := world.EntitySpawnOpts{Position: at.Vec3Middle(), SpawnFinalized: true}
		d := tx.AddEntity(NewDolphin(opts)).(*dolphin)
		m := d.b().ai.Mob(d.Ent, d)
		stack := item.NewStack(item.Diamond{}, 1)
		// At x=1.125 the item's near face just touches the water. Only the
		// second item reaches it after the .001 inset on each side.
		opts.Position[0] = 1.125
		dry := tx.AddEntity(NewItem(opts, stack)).(*Ent)
		dry.SetItemPickupDelay(0)
		opts.Position[0] = 1.12
		wet := tx.AddEntity(NewItem(opts, stack)).(*Ent)
		wet.SetItemPickupDelay(0)
		tx.AddEntity(NewItemPickupDelay(opts, stack, time.Nanosecond))
		tx.AddEntity(NewItemPickupDelay(opts, stack, -time.Nanosecond))
		if got := dolphinItems(m); len(got) != 1 || got[0].H() != wet.H() {
			t.Fatalf("dolphin should only play with the wet item at zero delay, found %d items", len(got))
		}
		// The item filter checks the delay independently of stack contents.
		wet.Behaviour().(*ItemBehaviour).takeLoot(1)
		if got := dolphinItems(m); len(got) != 1 || got[0].H() != wet.H() {
			t.Error("a depleted stack changed the zero-delay item filter")
		}
	})
}

func TestS27GuardianAndDrowned(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		d := tx.AddEntity(NewDrowned(opts)).(*Drowned)
		g := tx.AddEntity(NewGuardian(opts)).(*guardian)
		before := d.Health()
		g.Hurt(1, AttackDamageSource{Attacker: d})
		if d.Health() != before-2 {
			t.Errorf("stationary guardian returned %g thorns damage, want 2", before-d.Health())
		}
		g.b().moving = true
		second := tx.AddEntity(NewDrowned(opts)).(*Drowned)
		g.Hurt(3, AttackDamageSource{Attacker: second})
		if second.Health() != before {
			t.Error("moving guardian returned thorns damage")
		}
		if aquaticTouchesWater(tx, d) {
			t.Error("dry drowned registered as submerged")
		}
		tx.SetLiquid(cube.Pos{0, 66, 0}, block.Water{Depth: 8})
		if !aquaticTouchesWater(tx, d) {
			t.Error("water touching the upper body of an unticked drowned was missed")
		}
		d.b().ai.started = true
		d.b().ai.waterHeight = 0
		if aquaticTouchesWater(tx, d) {
			t.Error("started mob must use cached fluid contact")
		}
		d.b().ai.waterHeight = .2
		if !aquaticTouchesWater(tx, d) {
			t.Error("ignored positive cached fluid contact")
		}
	})
}

// Use a living test double for the armour stand ID so the exclusion is
// exercised even when the normal stand has no living component.
type s27StandType struct{ piglinType }

func (s27StandType) EncodeEntity() string { return "minecraft:armor_stand" }

func TestS27PufferfishStingsMobs(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		f := tx.AddEntity(NewPufferfish(opts)).(*pufferfish)
		p := tx.AddEntity(NewPiglin(opts)).(*Piglin)
		stand := tx.AddEntity(opts.New(s27StandType{}, piglinConfig{})).(*Piglin)
		b := f.behaviour()
		b.puffState = 2
		b.afterAiStep(b.ai.Mob(f.Ent, f))
		if p.Health() != p.MaxHealth()-3 || stand.Health() != stand.MaxHealth() {
			t.Errorf("sting damage to piglin/armour stand = %g/%g, want 3/0", p.MaxHealth()-p.Health(), stand.MaxHealth()-stand.Health())
		}
	})
}

func TestS27TurtleBlockSearch(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		turtle := tx.AddEntity(NewTurtle(opts)).(*Turtle)
		m := turtle.b().ai.Mob(turtle.Ent, turtle)
		m.AI.start(m)
		m.SetHome(cube.Pos{1, 65, 0}, 4)
		for _, start := range []int{0, -1} {
			// Compare a complete unsuccessful search with the shared Java
			// goal. Visit order breaks ties between equally good sites.
			var want, got []cube.Pos
			old := moveToBlock{verticalStart: start}
			*m.Random() = vanilla.NewLegacyRandom(27)
			old.canUse(m, 5, 1, func(_ *Mob, p cube.Pos) bool { want = append(want, p); return false })
			rng := m.Random().State()
			var goal turtleBlockGoal
			*m.Random() = vanilla.NewLegacyRandom(27)
			goal.search(m, 5, start, func(_ *Mob, p cube.Pos) bool { got = append(got, p); return false })
			if len(want) == 0 || !slices.Equal(got, want) || goal.nextStartTick != old.nextStartTick || rng != m.Random().State() {
				t.Errorf("search at %d changed the visited blocks, delay, or random draws", start)
			}
			if goal.search(m, 5, start, func(*Mob, cube.Pos) bool { return true }) || goal.nextStartTick != old.nextStartTick-1 || rng != m.Random().State() {
				t.Error("search ignored its cooldown")
			}
		}
	})
}

func TestS27TurtleNesting(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		sand := cube.Pos{0, 64, 0}
		tx.SetBlock(sand, block.Sand{}, &world.SetOpts{DisableBlockUpdates: true})
		opts := world.EntitySpawnOpts{Position: sand.Side(cube.FaceUp).Vec3Middle(), SpawnFinalized: true}
		parent := tx.AddEntity(NewTurtle(opts)).(*Turtle)
		mate := tx.AddEntity(NewTurtle(opts)).(*Turtle)
		parent.SetHomePos(sand)
		parent.breedingState().inLove, mate.breedingState().inLove = 600, 600
		parent.spawnChildFromBreeding(tx, mate)
		if parent.Age() != 6000 || mate.Age() != 6000 || parent.InLove() || mate.InLove() || !parent.b().hasEgg || mate.b().hasEgg {
			t.Fatal("expected two resting parents and one egg carrier")
		}
		m := parent.b().ai.Mob(parent.Ent, parent)
		m.AI.start(m)
		g := turtleLayEggGoal{turtle: parent.b()}
		if !g.CanUse(m) || g.pos != sand {
			t.Fatal("did not select sand beneath the parent")
		}
		g.Start(m)
		if !g.CanContinueToUse(m) {
			t.Fatal("nesting stopped at valid sand")
		}
		g.Tick(m)
		if !parent.LayingEgg() || !g.reached || g.tryTicks != -1 {
			t.Fatal("parent did not begin digging on reaching sand")
		}
		parent.b().turtle.layEggCounter = 201
		g.Tick(m)
		eggs, ok := tx.Block(sand.Side(cube.FaceUp)).(block.TurtleEgg)
		if !ok || eggs.Eggs < 1 || eggs.Eggs > 4 || parent.LayingEgg() || parent.b().hasEgg || !parent.InLove() || g.CanContinueToUse(m) {
			t.Error("laying did not leave one clutch and end the nesting goal")
		}
	})
}

func TestS27AquaticGrowthNBT(t *testing.T) {
	for _, typ := range []world.EntityType{axolotlType, turtleType, entityFrogType} {
		t.Run(typ.EncodeEntity(), func(t *testing.T) {
			tags := map[string]any{"Age": int32(292), "ForcedAge": int32(21), "AgeLocked": byte(1), "InLove": int32(69), "LoveCause": []int32{1, 2, 3, 4}}
			wire := binaryNBT(t, tags)
			var d world.EntityData
			typ.DecodeNBT(wire, &d)
			binaryNBTCase{typ: typ, native: tags}.checkTags(t, binaryNBT(t, typ.EncodeNBT(&d)))
		})
	}
}

func TestS27FrogBreedingAndAquaticDamage(t *testing.T) {
	w := s27World(t)
	if err := w.SetGameRule("mob_drops", false); err != nil {
		t.Fatal(err)
	}
	mustDo(t, w, func(tx *world.Tx) {
		v := &s27GrowthViewer{}
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		loader := world.NewLoader(1, w, v)
		defer loader.Close(tx)
		loader.Move(tx, opts.Position)
		loader.Load(tx, 9)
		f := tx.AddEntity(NewFrog(opts)).(*frog)
		mate := tx.AddEntity(NewFrog(opts)).(*frog)
		f.breedingState().inLove, mate.breedingState().inLove = 25, 25
		v.watch = f.H()
		before := randomOf(tx, f).State()
		f.spawnChildFromBreeding(tx, mate)
		if !f.Pregnant() || mate.Pregnant() || *f.ageTicks() != 6000 || *mate.ageTicks() != 6000 || f.InLove() || mate.InLove() {
			t.Error("breeding failed to reset both frogs and start one pregnancy")
		}
		if !slices.Equal(v.events, []string{"state", "hearts"}) || randomOf(tx, f).State() != before {
			t.Errorf("expected love reset then hearts without a loot draw, saw %v", v.events)
		}
		for _, spawn := range []func(world.EntitySpawnOpts) *world.EntityHandle{NewFrog, NewTurtle, NewAxolotl} {
			a := tx.AddEntity(spawn(opts)).(breeder)
			a.breedingState().inLove = 25
			v.watch = a.H()
			v.events = nil
			a.Hurt(1, AttackDamageSource{Attacker: f})
			if a.InLove() || !slices.Equal(v.events, []string{"state"}) {
				t.Errorf("%T hurt: love=%v, events=%v", a, a.InLove(), v.events)
			}
		}
	})
}

func TestS27AxolotlSensorUsesWaterContact(t *testing.T) {
	mustDo(t, s27World(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		a := tx.AddEntity(NewAxolotl(opts)).(*Axolotl)
		m := a.behaviour().ai.Mob(a.Ent, a)
		m.AI.start(m)
		opts.Position[0] += 3
		d := tx.AddEntity(NewDrowned(opts)).(*Drowned)
		br := a.behaviour().br
		br.set(memNearestVisibleLivingEntities, &nearestVisibleLiving{entities: []*world.EntityHandle{d.H()}, seen: map[*world.EntityHandle]bool{d.H(): true}})
		check := func(want bool) {
			t.Helper()
			axolotlAttackablesSensor{}.doTick(m, br)
			target := br.entity(m, memNearestAttackable)
			if (target != nil && target.H() == d.H()) != want {
				t.Errorf("axolotl target %T, want drowned=%v", target, want)
			}
		}
		check(false)
		tx.SetLiquid(cube.Pos{3, 65, 0}, block.Water{Depth: 8})
		check(true)
		d.b().ai.started = true
		d.b().ai.waterHeight = 0
		check(false)
	})
}
