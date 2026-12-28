package entity_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func farmer(t *testing.T, tx *world.Tx, xp int32) *entity.Villager {
	t.Helper()
	h, err := entity.NewFromStructureNBT(map[string]any{"id": "minecraft:villager", "Xp": xp,
		"VillagerData": map[string]any{"type": "minecraft:plains", "profession": "minecraft:farmer", "level": int32(1)}},
		world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}, SpawnFinalized: true})
	if err != nil {
		t.Fatal(err)
	}
	return tx.AddEntity(h).(*entity.Villager)
}

func TestVillagerTradesDropExperience(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		xp           int32
		minXP, maxXP int
	}{
		{name: "trade", minXP: 3, maxXP: 6},
		// Reaching apprentice adds five experience to the trade's.
		{name: "promotion", xp: 9, minXP: 8, maxXP: 11},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := traderTestWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				v := farmer(t, tx, c.xp)
				p := addSurvivalPlayer(tx, mgl64.Vec3{2.5, 64, .5})
				offers, err := v.MerchantOffers()
				if err != nil || len(offers) == 0 {
					t.Fatalf("farmer has no offers: %v", err)
				}
				if ok, err := v.CompleteMerchantTrade(tx, p, 0); !ok || err != nil {
					t.Fatalf("trade rejected: %v", err)
				}
				if xp, _ := deathDrops(tx); xp < c.minXP || xp > c.maxXP {
					t.Fatalf("trade dropped %d experience, want %d-%d", xp, c.minXP, c.maxXP)
				}
			})
		})
	}
}

func TestVillagerTradeScreenShowsItsProfessionAndUnlockedTier(t *testing.T) {
	t.Parallel()
	w := traderTestWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		v := farmer(t, tx, 0)
		if v.MerchantName() != "entity.villager.farmer" {
			t.Errorf("trade screen title %q, want entity.villager.farmer", v.MerchantName())
		}
		offers, _ := v.MerchantOffers()
		for _, o := range offers {
			// Bedrock unlocks offers up to the villager's level minus one.
			if o.Tier != v.MerchantLevel()-1 {
				t.Errorf("novice offer has tier %d, want %d", o.Tier, v.MerchantLevel()-1)
			}
		}
	})
}

type merchantOpenerStub struct {
	*player.Player
	opened bool
}

func (m *merchantOpenerStub) OpenMerchant(world.Entity, entity.Merchant, *world.Tx) {
	m.opened = true
}

type soundRecorderViewer struct {
	world.NopViewer
	sounds []world.Sound
}

func (v *soundRecorderViewer) ViewSound(_ mgl64.Vec3, s world.Sound) {
	v.sounds = append(v.sounds, s)
}

func spawnVillagerWithProfession(t *testing.T, tx *world.Tx, profession string, level int32, offersGenerated bool) *entity.Villager {
	t.Helper()
	nbt := map[string]any{
		"id":           "minecraft:villager",
		"Xp":           int32(0),
		"VillagerData": map[string]any{"type": "minecraft:plains", "profession": profession, "level": level},
	}
	if offersGenerated {
		nbt["OffersGenerated"] = byte(1)
	}
	h, err := entity.NewFromStructureNBT(nbt, world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}, SpawnFinalized: true})
	if err != nil {
		t.Fatal(err)
	}
	return tx.AddEntity(h).(*entity.Villager)
}

func TestVillagerInteractRejectsUnemployedAndNitwit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name            string
		profession      string
		level           int32
		offersGenerated bool
		wantOpen        bool
	}{
		{name: "unemployed", profession: "minecraft:none", level: 1, wantOpen: false},
		{name: "empty profession", profession: "", level: 1, wantOpen: false},
		{name: "nitwit", profession: "minecraft:nitwit", level: 1, wantOpen: false},
		{name: "zero-offer farmer", profession: "minecraft:farmer", level: 1, offersGenerated: true, wantOpen: false},
		{name: "farmer with offers", profession: "minecraft:farmer", level: 1, wantOpen: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := traderTestWorld(t)
			viewer := &soundRecorderViewer{}
			loader := world.NewLoader(2, w, viewer)
			<-w.Exec(func(tx *world.Tx) {
				loader.Move(tx, mgl64.Vec3{.5, 64, .5})
				loader.Load(tx, 25)
			})
			<-w.Exec(func(tx *world.Tx) {
				defer loader.Close(tx)
				v := spawnVillagerWithProfession(t, tx, c.profession, c.level, c.offersGenerated)
				p := addSurvivalPlayer(tx, mgl64.Vec3{2.5, 64, .5})
				opener := &merchantOpenerStub{Player: p}
				if !v.Interact(tx, opener, nil) {
					t.Fatal("Interact returned false, want true")
				}
				if opener.opened != c.wantOpen {
					t.Fatalf("OpenMerchant called = %v, want %v", opener.opened, c.wantOpen)
				}
				hasNoSound := false
				for _, s := range viewer.sounds {
					if cs, ok := s.(sound.Custom); ok && cs.Name == "entity.villager.no" {
						hasNoSound = true
					}
				}
				if hasNoSound == c.wantOpen {
					t.Fatalf("played entity.villager.no = %v, want %v (sounds=%#v)", hasNoSound, !c.wantOpen, viewer.sounds)
				}
				if !c.wantOpen && v.StartTrading(p.H()) {
					t.Fatal("StartTrading returned true for non-trading villager")
				}
			})
		})
	}
}

func TestVillagerStartTradingGeneratesOffers(t *testing.T) {
	t.Parallel()
	w := traderTestWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		v := farmer(t, tx, 0)
		p := addSurvivalPlayer(tx, mgl64.Vec3{2.5, 64, .5})
		if !v.StartTrading(p.H()) {
			t.Fatal("StartTrading returned false for freshly spawned employed farmer")
		}
		other := addSurvivalPlayer(tx, mgl64.Vec3{3.5, 64, .5})
		if v.StartTrading(other.H()) {
			t.Fatal("StartTrading accepted a second customer while already trading")
		}
	})
}
