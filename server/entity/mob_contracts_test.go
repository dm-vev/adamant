package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestMobConversionMemoryAndFlags(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}, SpawnFinalized: true}
		from := tx.AddEntity(NewPiglin(opts)).(*Piglin)
		to := tx.AddEntity(NewPiglin(opts)).(*Piglin)
		target := tx.AddEntity(NewCow(opts)).(*Cow)
		id := target.H().UUID()
		from.p().br.setWithExpiry(memAngryAt, id, 600)
		from.MobAI().NoAI = true
		to.SetPersistenceRequired(true)

		convertCommon(tx, from, to, conversion{})
		if got, ok := to.p().br.get(memAngryAt); !ok || got != id {
			t.Errorf("converted anger target = %v, want %v", got, id)
		}
		if !to.MobAI().NoAI || !to.PersistenceRequired() {
			t.Error("conversion lost the source NoAI flag or the destination persistence flag")
		}

		// A mob without a brain still receives the flags. NoAI is replaced
		// while persistence is inherited from either mob.
		from.MobAI().NoAI = false
		from.SetPersistenceRequired(true)
		target.MobAI().NoAI = true
		convertCommon(tx, from, target, conversion{})
		if target.MobAI().NoAI || !target.PersistenceRequired() {
			t.Error("conversion to a mob without a brain did not transfer flags")
		}
	})
}

func TestMobDeathCreditWindow(t *testing.T) {
	w := world.Config{Entities: DefaultRegistry, Synchronous: true}.New()
	defer w.Close()
	mustDo(t, w, func(tx *world.Tx) {
		player := addDespawnPlayer(tx, 1)
		victim := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}})).(*Cow)
		ai := victim.MobAI()
		ai.tickCount = 37
		ai.Hurt(AttackDamageSource{Attacker: player})
		ai.tickCount += 100
		if killer, credit := deathCredit(tx, victim, DrowningDamageSource{}); killer != nil || credit == nil || credit.H() != player.H() {
			t.Error("an indirect death at 100 ticks should still credit the player")
		}
		ai.tickCount++
		if _, credit := deathCredit(tx, victim, DrowningDamageSource{}); credit != nil {
			t.Error("an indirect death at 101 ticks should no longer credit the player")
		}
	})
}

func TestMobPersistencePreservesDefaults(t *testing.T) {
	var data world.EntityData
	CowConfig{}.Apply(&data)
	ai := data.Data.(mobAIBehaviour).mobAI()
	ai.persistent, ai.NoAI = true, true
	decodePersistence(&data, map[string]any{"Persistent": byte(0), "NoAI": false, "Air": int16(0)})
	got := encodePersistence(&data)
	if got["Persistent"] != byte(1) || got["NoAI"] != byte(1) || got["Air"] != int16(0) {
		t.Errorf("persistence flags or explicit zero air changed on load: %v", got)
	}

	// Species that manage their own air keep the shared Air tag out of
	// both directions of the persistence contract.
	ocean := &oceanBase{}
	data.Data = ocean
	decodePersistence(&data, map[string]any{"Air": int16(72)})
	if _, saved := encodePersistence(&data)["Air"]; saved || ocean.ai.airSet {
		t.Error("shared persistence took over a species' own air supply")
	}
}
