package entity

import (
	"reflect"
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type mountEquipSounds struct {
	world.NopHandler
	heard []world.Sound
}

func (s *mountEquipSounds) HandleSound(_ *world.Context, event world.Sound, _ mgl64.Vec3) {
	s.heard = append(s.heard, event)
}

func TestObjectDispenserOwnedNautilus(t *testing.T) {
	const owner = "9feea5a4-8549-4232-8d40-3099bd7dafbe"
	for _, typ := range []world.EntityType{entityNautilusType, entityZombieNautilusType} {
		t.Run(typ.EncodeEntity(), func(t *testing.T) {
			w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
			defer w.Close()
			sounds := &mountEquipSounds{}
			w.Handle(sounds)
			// Nautili retain the owner tag in native NBT. Only Tame is
			// promoted to live state for the equipment check.
			tags := binaryNBT(t, map[string]any{"Tame": byte(1), "Owner": [4]int32(uuidIntArray(owner))})
			opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}
			h := opts.New(typ, canonicalNBTConfig{typeOf: typ, data: tags})
			<-w.Exec(func(tx *world.Tx) {
				m := tx.AddEntity(h)
				before := w.EntityNBT(h)
				equip := tx.World().EntityRegistry().Config().EquipWithDispenser
				iron := item.NewStack(item.NautilusArmor{Material: item.NautilusArmorIron}, 1)
				diamond := item.NewStack(item.NautilusArmor{Material: item.NautilusArmorDiamond}, 1)
				if !equip(tx, m, iron) || equip(tx, m, diamond) {
					t.Error("expected only the first armour dispense to succeed")
				}
				after := w.EntityNBT(h)
				if uuidString(after["Owner"]) != owner || after["Tame"] != byte(1) || !item.MapNBT(after, "BodyArmor").Equal(iron) {
					t.Error("expected the original owner, tame flag and iron armour")
				}
				delete(before, "BodyArmor")
				delete(after, "BodyArmor")
				if !reflect.DeepEqual(before, after) {
					t.Error("equipping changed other actor data")
				}
				want := sound.Custom{Name: "item.armor.equip_nautilus", Volume: 1, Pitch: 1}
				if len(sounds.heard) != 1 || sounds.heard[0] != want {
					t.Errorf("sounds = %v, want exactly one %v", sounds.heard, want)
				}
			})
		})
	}
}

func TestObjectFangAllies(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}
		caster := tx.AddEntity(NewEvoker(opts))
		other := tx.AddEntity(NewEvoker(opts))
		v := tx.AddEntity(NewVex(opts)).(*vex)
		v.state().vexOwner = caster.H()
		if !fangAlly(caster, v) || fangAlly(other, v) || fangAlly(nil, v) {
			t.Error("only the summoner's fangs should spare its vex")
		}
		for _, spawn := range []func(world.EntitySpawnOpts) *world.EntityHandle{NewEvoker, NewVindicator, NewPillager, NewRavager, NewWitch} {
			raider := tx.AddEntity(spawn(opts))
			if !fangAlly(caster, raider) || !fangAlly(nil, raider) {
				t.Errorf("fangs should spare %s even without a caster", raider.H().Type().EncodeEntity())
			}
		}
	})
}

func TestObjectDispenserMountEquipment(t *testing.T) {
	w := world.Config{Synchronous: true, Entities: DefaultRegistry}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		saddle := item.NewStack(item.Saddle{}, 1)
		armour := item.NewStack(item.NautilusArmor{Material: item.NautilusArmorIron}, 1)
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}
		for _, zombie := range []bool{false, true} {
			var typ world.EntityType = entityNautilusType
			if zombie {
				typ = entityZombieNautilusType
			}
			m := tx.AddEntity(opts.New(typ, nautilusConfig{zombie: zombie, tamed: true})).(interface {
				world.Entity
				Saddled() bool
				SetAge(int)
				BodyArmor() item.Stack
			})
			m.SetAge(-1)
			if equipWithDispenser(tx, m, saddle) || equipWithDispenser(tx, m, armour) {
				t.Errorf("young %s accepted equipment", typ.EncodeEntity())
			}
			m.SetAge(0)
			for _, stack := range []item.Stack{saddle, armour} {
				if !equipWithDispenser(tx, m, stack) || equipWithDispenser(tx, m, stack) {
					t.Errorf("%s should accept %T exactly once", typ.EncodeEntity(), stack.Item())
				}
			}
			if equipWithDispenser(tx, m, item.NewStack(item.Shears{}, 1)) || !m.Saddled() || !m.BodyArmor().Equal(armour) {
				t.Errorf("%s lost equipment", typ.EncodeEntity())
			}
		}
	})
}

func TestEvokerFangsYCheckWarmupAndTargets(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		fangPos := mgl64.Vec3{0.5, 64, 0.5}
		fang := tx.AddEntity(NewEvokerFangs(world.EntitySpawnOpts{Position: fangPos}, nil, 5)).(*Ent)
		fb := fang.Behaviour().(*evokerFangsBehaviour)
		// During warmup, age must not increment.
		for range 5 {
			fb.Tick(fang, tx)
		}
		if fb.warmup != 0 || fb.age != 0 {
			t.Fatalf("after 5 warmup ticks: warmup=%d age=%d, want 0, 0", fb.warmup, fb.age)
		}
		cowGround := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: fangPos})).(Living)
		cowHigh := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: fangPos.Add(mgl64.Vec3{0, 200, 0})})).(Living)
		for range 14 {
			fb.Tick(fang, tx)
		}
		if cowGround.Health() >= cowGround.MaxHealth() {
			t.Fatal("evoker fangs did not hurt living entity at ground level")
		}
		if cowHigh.Health() < cowHigh.MaxHealth() {
			t.Fatal("evoker fangs hit entity 200 blocks above")
		}
	})
}
