package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestS30VillagerLookCategories(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}}
		m, _ := mobOf(tx.AddEntity(NewVillager(opts)))
		br := m.brain()
		// After cat, villager and player, the six category choices are
		// equally weighted. A missing category must not match creature (0).
		choices := villagerFullLook().b.(*gateBehavior).children[3:9]
		for i, h := range []*world.EntityHandle{
			NewCow(opts), NewDolphin(opts), NewAxolotl(opts), NewGlowSquid(opts), NewCod(opts), NewZombie(opts), NewIronGolem(opts),
		} {
			tx.AddEntity(h)
			br.set(memNearestVisibleLivingEntities, &nearestVisibleLiving{
				entities: []*world.EntityHandle{h}, seen: map[*world.EntityHandle]bool{h: true},
			})
			for j, choice := range choices {
				br.erase(memLookTarget)
				if choice.weight != 1 || choice.b.tryStart(m, 0) != (i == j) {
					t.Errorf("unexpected look choice %d for %s", j, h.Type().EncodeEntity())
				}
				choice.b.doStop(m, 0)
			}
		}
	})
}

func TestS30VillagerPanicAndGolem(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}}
		v := tx.AddEntity(NewVillager(opts)).(*Villager)
		v.MarkSlept(1)
		m, _ := mobOf(v)
		br := m.brain()
		z := tx.AddEntity(NewZombieVillager(opts)).H()
		br.set(memNearestVisibleLivingEntities, &nearestVisibleLiving{
			entities: []*world.EntityHandle{z}, seen: map[*world.EntityHandle]bool{z: true},
		})
		villagerHostilesSensor{}.doTick(m, br)
		newVillagerPanicTrigger(v.behaviour()).tryStart(m, 2)
		br.set(memNearestLivingEntities, []*world.EntityHandle{z, tx.AddEntity(NewSnowGolem(opts)).H()})
		villagerGolemSensor{}.doTick(m, br)
		if !v.Panicking() || !v.WantsToSpawnGolem(2) {
			t.Error("panicking villager should still want an iron golem near a snow golem")
		}

		p := cube.Pos{8, 64, 8}
		tx.SetBlock(p.Side(cube.FaceDown), block.Stone{}, nil)
		if !ironGolemFits(tx, p) {
			t.Error("open space on solid ground rejected")
		}
		// A villager just outside the centre block still overlaps the golem's 1.4-wide box.
		tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: p.Vec3Middle().Add(mgl64.Vec3{.95, 0, 0})}))
		if ironGolemFits(tx, p) {
			t.Error("golem fit through an overlapping entity")
		}
		g := tx.AddEntity(NewIronGolem(opts)).H()
		br.set(memNearestLivingEntities, []*world.EntityHandle{z, g})
		villagerGolemSensor{}.doTick(m, br)
		if v.WantsToSpawnGolem(2) || br.timeUntilExpiry(memGolemDetectedRecently) != 599 {
			t.Error("iron golem did not suppress summoning for the expected duration")
		}
	})
}

func TestS30VillagerThrows(t *testing.T) {
	mustDo(t, villagerLayerWorld(t), func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}}
		v := tx.AddEntity(NewVillager(opts)).(*Villager)
		m, _ := mobOf(v)
		if err := v.Inventory().SetItem(0, item.NewStack(item.Wheat{}, 40)); err != nil {
			t.Error(err)
			return
		}
		delta := mgl64.Vec3{3, 2, -4}
		target := tx.AddEntity(NewVillager(world.EntitySpawnOpts{Position: v.Position().Add(delta)}))
		v.behaviour().throwHalfStack(m, func(item.Stack) bool { return true }, target)
		// A gift to a target at the same position has zero velocity.
		v.behaviour().throwGift(m, v)
		const offset = float64(float32(.3))
		hand := mgl64.Vec3{2, m.EyeY() - offset, 2}
		var shared, gifts int
		for e := range tx.Entities() {
			if e.H().Type() != ItemType {
				continue
			}
			drop := e.(*Ent)
			s := drop.Behaviour().(*ItemBehaviour).Item()
			var want mgl64.Vec3
			if _, ok := s.Item().(item.Wheat); ok {
				shared += s.Count()
				want = delta.Normalize().Mul(offset)
			} else {
				gifts += s.Count()
			}
			if drop.Position() != hand || drop.Velocity() != want {
				t.Errorf("drop from %v at %v, want %v at %v", drop.Position(), drop.Velocity(), hand, want)
			}
		}
		left, _ := v.Inventory().Item(0)
		if left.Count() != 20 || shared != 20 || gifts == 0 {
			t.Errorf("retained %d, shared %d, gifts %d", left.Count(), shared, gifts)
		}
	})
}

func TestS30ZombieVillagerRoundTrip(t *testing.T) {
	w := villagerLayerWorld(t)
	w.SetDifficulty(world.DifficultyHard)
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 2}}
		c := villagerBehaviourConfig{Age: -32, Profession: "minecraft:farmer", Type: "minecraft:desert", Level: 3, XP: 89}
		v := tx.AddEntity(opts.New(entityVillagerType, c)).(*Villager)
		original := v.H()
		r := vanilla.NewLegacyRandom(7)
		zombifyVillager(tx, v, &r)
		var zombie *ZombieVillager
		for e := range tx.Entities() {
			if z, ok := e.(*ZombieVillager); ok {
				zombie = z
			}
		}
		if zombie == nil {
			t.Error("no zombie villager after conversion on hard")
			return
		}
		zombie.finishCure(tx)
		for e := range tx.Entities() {
			if cured, ok := e.(*Villager); ok && cured.H() != original {
				if cured.Age() != c.Age || cured.Profession() != c.Profession || cured.Variant() != c.Type ||
					cured.MerchantLevel() != c.Level || cured.MerchantXP() != c.XP {
					t.Error("cured villager lost its age, profession, variant or trade progress")
				}
				return
			}
		}
		t.Error("cure did not produce a villager")
	})
}
