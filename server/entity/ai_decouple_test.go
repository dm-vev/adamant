package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestAILegacySolid(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		for i, tc := range []struct {
			b    world.Block
			want bool
		}{
			// Diodes share the thin carpet model, but support paintings.
			{block.RedstoneRepeater{}, true},
			{block.RedstoneComparator{}, true},
			{block.Carpet{Colour: item.ColourWhite()}, false},
			// A half slab's mean extent is 5/6, above the solidity threshold.
			{block.Slab{Block: block.Stone{}}, true},
			{block.Slab{Block: block.Stone{}, Top: true}, true},
			{block.Air{}, false},
		} {
			pos := cube.Pos{i, 64, 0}
			tx.SetBlock(pos, tc.b, &world.SetOpts{DisableBlockUpdates: true})
			if got := legacySolid(tx, tc.b, pos); got != tc.want {
				t.Errorf("legacySolid(%T at %v) = %v, want %v", tc.b, pos, got, tc.want)
			}
			if got := solidAtWorld(tx, pos); got != tc.want {
				t.Errorf("navigation solidity for %T at %v = %v, want %v", tc.b, pos, got, tc.want)
			}
			canvas := PaintingMotive{Width: 1, Height: 1}
			if got := paintingSurvives(tx, pos.Side(cube.FaceNorth), cube.North, canvas, nil); got != tc.want {
				t.Errorf("painting support for %T at %v = %v, want %v", tc.b, pos, got, tc.want)
			}
		}
	})
}

// aiWheatEater provides a food preference without implementing breeder.
type aiWheatEater struct{ world.Entity }

func (aiWheatEater) breedingFood(s item.Stack) bool { return itemNamed(s, "minecraft:wheat") }

func TestAIAnimalTemptation(t *testing.T) {
	wheat := item.NewStack(item.Wheat{}, 1)
	stick := item.NewStack(item.Stick{}, 1)
	for _, tc := range []struct {
		name string
		self world.Entity
	}{{"cow", &Cow{}}, {"foodOnly", aiWheatEater{}}} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Mob{Self: tc.self}
			if !animalTemptation(m, wheat) || animalTemptation(m, stick) || animalTemptation(m, item.Stack{}) {
				t.Error("the food sensor did not follow the entity's wheat preference")
			}
		})
	}
	if animalTemptation(&Mob{Self: &Ent{}}, wheat) {
		t.Error("entity without a food preference was tempted")
	}
}

// A rider must expose its UUID when the mount reopens it from its seat.
type aiRiderType struct{ round3PlayerType }
type aiRider struct{ *Ent }

func (aiRiderType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &aiRider{&Ent{tx: tx, handle: h, data: d}}
}

func (r *aiRider) UUID() uuid.UUID { return r.H().UUID() }

func TestAIMountTamingThreshold(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		h := tx.AddEntity(NewHorse(opts)).(*horse)
		rider := tx.AddEntity(opts.New(aiRiderType{}, round3NoopConfig{})).(*aiRider)
		m := h.b().ai.Mob(h.Ent, h)
		g := runAroundLikeCrazyGoal{mount: h.b()}
		// This stream rolls 0 for the 1-in-25 attempt, then 44 for temper.
		// The horse only accepts a rider when the roll is strictly lower.
		for _, temper := range []int{44, 45} {
			h.b().temper = temper
			*m.Random() = vanilla.NewLegacyRandom(19)
			if !MountVehicle(tx, h, rider) {
				t.Fatal("could not mount the untamed horse")
			}
			g.Tick(m)
			if temper == 44 && (h.Tamed() || h.Temper() != 49 || rider.Riding() != nil || g.mount.vehicle()) {
				t.Fatal("a tied roll must buck the rider and add five temper")
			}
		}
		if !h.Tamed() || h.b().owner != rider.UUID().String() || rider.Riding() != h.H() {
			t.Fatal("winning roll did not tame the horse and retain its owner in the saddle")
		}
		before := m.Random().State()
		g.Tick(m)
		if g.CanUse(m) || g.CanContinueToUse(m) || m.Random().State() != before {
			t.Error("a tamed horse continued the taming goal or consumed another random draw")
		}
	})
}

func TestAIBreedGoalPartner(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		add := func(x float64) *Sheep {
			s := tx.AddEntity(NewSheep(world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, .5}})).(*Sheep)
			s.breedingState().inLove = 2
			return s
		}
		self, near, far := add(.5), add(1.5), add(3.5)
		m := self.behaviour().ai.Mob(self.Ent, self)
		g := newBreedGoal(1)
		near.behaviour().panic = &panicGoal{running: true}
		if !g.CanUse(m) || g.partner != far.H() || !g.CanContinueToUse(m) {
			t.Fatal("goal did not skip the panicking partner")
		}
		near.behaviour().panic.running = false
		g.Stop(m)
		if !g.CanUse(m) || g.partner != near.H() {
			t.Fatal("goal did not choose the nearest eligible partner")
		}
		tickAgeing(near, tx)
		if !g.CanContinueToUse(m) {
			t.Fatal("goal stopped before love expired")
		}
		tickAgeing(near, tx)
		if g.CanContinueToUse(m) {
			t.Fatal("goal continued after love expired")
		}
	})
}

func TestAISheepGraze(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		ground := cube.Pos{1, 63, 1}
		opts := world.EntitySpawnOpts{Position: ground.Side(cube.FaceUp).Vec3Middle()}
		lamb := tx.AddEntity(opts.New(entitySheepType, sheepConfig{AgeTicks: -2400, Sheared: true})).(*Sheep)
		b := lamb.behaviour()
		g := newEatBlockGoal(b.ate)
		graze := func(floor world.Block) {
			tx.SetBlock(ground, floor, nil)
			g.eatAnimationTick = adjustedTickDelay(g, 4) + 1
			g.Tick(b.ai.Mob(lamb.Ent, lamb))
		}
		graze(block.Dirt{})
		if !lamb.Sheared() || b.ageTicks != -2400 {
			t.Fatal("grazing dirt changed the lamb")
		}
		b.breeding.ageLocked = true
		graze(block.Grass{})
		if _, dirt := tx.Block(ground).(block.Dirt); !dirt || lamb.Sheared() || b.ageTicks != -2400 {
			t.Fatal("a growth-locked lamb should eat grass and regrow wool without ageing")
		}
		b.breeding.ageLocked = false
		graze(block.Grass{})
		if b.ageTicks != -1200 {
			t.Errorf("age after grazing = %d, want -1200", b.ageTicks)
		}
	})
}

func TestAIMountBreeding(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 65, .5}, SpawnFinalized: true}
		h := tx.AddEntity(mountConfig{Kind: mountHorse, Tamed: true}.spawn(opts)).(*horse)
		d := tx.AddEntity(mountConfig{Kind: mountDonkey, Tamed: true}.spawn(opts)).(*donkey)
		food := item.NewStack(item.GoldenCarrot{}, 1)
		if !h.fedFood(nil, food, nil) || !h.InLove() || h.matesWith(d) {
			t.Fatal("one fed parent should be in love but unable to breed alone")
		}
		if !d.fedFood(nil, food, nil) || !h.matesWith(d) || !d.matesWith(h) {
			t.Fatal("two fed and tamed adults should be able to breed")
		}
		h.b().health.AddHealth(-1)
		if h.matesWith(d) || d.matesWith(h) {
			t.Fatal("an injured parent was eligible to breed")
		}
		h.Heal(1, nil)
		rng := vanilla.NewLegacyRandom(42)
		h.b().ai.random = &rng
		foal := tx.AddEntity(h.breedOffspring(tx, d)).(*mule)
		if foal.Tamed() || foal.b().ageTicks != babyStartAge || foal.Health() != foal.MaxHealth() {
			t.Error("expected an untamed newborn mule at full health")
		}
		// Seed 42 uses three draws per attribute. Health reflects back
		// below 30, then jump strength and speed use the next six draws.
		for _, attr := range []struct {
			name      string
			got, want float64
		}{
			{"health", foal.Health(), 29.67074008931194},
			{"jump strength", foal.JumpStrength(), .6438266294951792},
			{"speed", foal.Speed(), .184653895214268},
		} {
			if math.IsNaN(attr.got) || math.Abs(attr.got-attr.want) > 1e-12 {
				t.Errorf("mule %s = %g, want %g", attr.name, attr.got, attr.want)
			}
		}
	})
}

func TestAIItemPistonPush(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		pos, vel := mgl64.Vec3{.5, 65, .5}, mgl64.Vec3{.25, .125, -.25}
		e := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos, Velocity: vel}, item.NewStack(item.Stick{}, 1))).(*Ent)
		tx.SetBlock(cube.Pos{1, 65, 0}, block.Stone{}, nil)
		e.MoveByPiston(mgl64.Vec3{.25, 0, 0}, tx)
		if e.Position() != (mgl64.Vec3{.75, 65, .5}) || e.Velocity() != vel {
			t.Fatalf("unobstructed push changed position or velocity incorrectly: %v, %v", e.Position(), e.Velocity())
		}
		// Stop one item half-width short of the wall and clear only X velocity.
		e.MoveByPiston(mgl64.Vec3{.5, 0, 0}, tx)
		if e.Position() != (mgl64.Vec3{.875, 65, .5}) || e.Velocity() != (mgl64.Vec3{0, .125, -.25}) {
			t.Errorf("clipped push left position %v and velocity %v", e.Position(), e.Velocity())
		}
	})
}
