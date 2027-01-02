package entity

import (
	"reflect"
	"runtime"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/biome"
	"github.com/dm-vev/adamant/server/world/generator"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// villagerArchNBT passes through the binary codec too, so a change in NBT
// tag types cannot hide behind matching Go map encoders and decoders.
func villagerArchNBT(t *testing.T, src map[string]any) map[string]any {
	t.Helper()
	raw, err := nbt.Marshal(src)
	if err != nil {
		t.Fatal(err)
	}
	var dst map[string]any
	if err := nbt.Unmarshal(raw, &dst); err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestMobHomeNBTRoundTrip(t *testing.T) {
	for _, home := range []mobHome{
		{pos: cube.Pos{}, radius: 0},
		{pos: cube.Pos{-1 << 31, -64, 1<<31 - 1}, radius: 32},
		noHome,
	} {
		tags := map[string]any{}
		home.write(tags)
		if !home.set() && len(tags) != 0 {
			t.Fatalf("unrestricted mob wrote home tags %v", tags)
		}
		if got := readMobHome(villagerArchNBT(t, tags)); got != home {
			t.Errorf("decoded home %+v, want %+v", got, home)
		}
	}
	for _, tags := range []map[string]any{
		{"home_radius": int32(1)},
		{"home_pos": []int32{1, 2, 3}},
		{"home_pos": []int32{1, 2, 3}, "home_radius": int64(1)},
		{"home_pos": []int32{1, 2}, "home_radius": int32(1)},
		{"home_pos": []int32{1, 2, 3, 4}, "home_radius": int32(1)},
		{"home_pos": []any{int32(1), int32(2), int32(3)}, "home_radius": int32(1)},
	} {
		if got := readMobHome(tags); got != noHome {
			t.Errorf("accepted malformed home %v as %+v", tags, got)
		}
	}
}

func TestVillagerArchBrainMemoriesNBT(t *testing.T) {
	want := villagerPendingMemories{
		home: cube.Pos{}, hasHome: true,
		jobSite: cube.Pos{-11, 64, 3}, hasJobSite: true,
		potentialJobSite: cube.Pos{4, -23, 17}, hasPotentialJobSite: true,
		meetingPoint: cube.Pos{80, 92, -6}, hasMeetingPoint: true,
		lastSlept: 917, hasSlept: true, golemDetectedUntil: 1545,
	}
	// Save a running brain. Golem detection is a TTL in memory and an
	// absolute tick in NBT. A home at the origin is a valid, present POI.
	b := villagerBehaviourConfig{}.New()
	b.ai.started, b.lastTick = true, 1200
	for mem, pos := range map[memoryType]cube.Pos{
		memHome: want.home, memJobSite: want.jobSite,
		memPotentialJobSite: want.potentialJobSite, memMeetingPoint: want.meetingPoint,
	} {
		b.br.set(mem, globalPos{dim: world.Overworld, pos: pos})
	}
	b.br.set(memLastSlept, want.lastSlept)
	b.br.setWithExpiry(memGolemDetectedRecently, true, 345)
	data := &world.EntityData{Data: b}
	tags := villagerArchNBT(t, entityVillagerType.EncodeNBT(data))
	var loaded world.EntityData
	entityVillagerType.DecodeNBT(tags, &loaded)
	if got := loaded.Data.(*villagerBehaviour).pending; got != want {
		t.Fatalf("decoded memories %+v, want %+v", got, want)
	}

	// Saving again before the first tick must preserve pending memories.
	var reloaded world.EntityData
	entityVillagerType.DecodeNBT(villagerArchNBT(t, entityVillagerType.EncodeNBT(&loaded)), &reloaded)
	if got := reloaded.Data.(*villagerBehaviour).pending; got != want {
		t.Errorf("pending memories after resave %+v, want %+v", got, want)
	}

	// An abandoned POI must not come back from the previous native tags.
	data.NativeNBT = tags
	b.br.erase(memPotentialJobSite)
	want.potentialJobSite, want.hasPotentialJobSite = cube.Pos{}, false
	entityVillagerType.DecodeNBT(villagerArchNBT(t, entityVillagerType.EncodeNBT(data)), &reloaded)
	if got := reloaded.Data.(*villagerBehaviour).pending; got != want {
		t.Errorf("memories after releasing job site %+v, want %+v", got, want)
	}
}

func TestVillagerArchGossipAndOffersNBT(t *testing.T) {
	const target = "01234567-89ab-4cde-8fed-cba987654321"
	const tick = int64(1<<40 + 200)
	offer := MerchantOffer{
		Input: item.NewStack(item.Emerald{}, 3), SecondaryInput: item.NewStack(item.Wheat{}, 6),
		Output: item.NewStack(item.Bread{}, 4).WithLore("Fresh", "Wheat"), Uses: 2, MaxUses: 12, XP: 7, RewardXP: true,
		Demand: 5, SpecialPrice: -2, Tier: 3, PriceMultiplier: .125,
	}
	b := villagerBehaviourConfig{
		Profession: "minecraft:farmer", Type: "minecraft:taiga", Level: 4, XP: 160, Age: 234, FoodLevel: 17,
		Inventory: []villagerInventorySlot{
			{Slot: 0, Stack: item.NewStack(item.Wheat{}, 31)},
			{Slot: 7, Stack: item.NewStack(item.Bread{}, 9).WithCustomName("Rye").WithLore("First", "Second")},
		},
		Home: cube.Pos{}, HasHome: true, JobSite: cube.Pos{-4, 65, 7}, HasJobSite: true,
		MeetingPoint: cube.Pos{2, -8, 11}, HasMeetingPoint: true, LastSlept: tick - 1, HasSlept: true,
		Offers: []MerchantOffer{offer}, OffersGenerated: true,
		LastGossipDecay: tick, LastRestock: tick + 140, RestocksToday: 1,
	}.New()
	b.lastGossip, b.restockCheckDay = tick+80, tick/24000
	b.health.SetMaxHealth(36)
	b.health.AddHealth(5)
	b.addGossip(target, "major_positive", 20)
	b.addGossip(target, "minor_negative", 8)
	b.addGossip("fedcba98-7654-4321-89ab-0123456789ab", "trading", 6)
	tags := villagerArchNBT(t, entityVillagerType.EncodeNBT(&world.EntityData{Data: b}))
	var loaded world.EntityData
	entityVillagerType.DecodeNBT(tags, &loaded)
	got := loaded.Data.(*villagerBehaviour)
	if !reflect.DeepEqual(got.gossips, b.gossips) || got.lastGossipDecay != tick || got.reputation(target) != 92 {
		t.Errorf("gossip after load %v, decay tick %d, reputation %d", got.gossips, got.lastGossipDecay, got.reputation(target))
	}
	if got.lastGossip != b.lastGossip || got.restockCheckDay != b.restockCheckDay {
		t.Errorf("last gossip %d, restock check day %d, want %d and %d", got.lastGossip, got.restockCheckDay, b.lastGossip, b.restockCheckDay)
	}
	if got.profession != b.profession || got.level != 4 || got.xp != 160 || got.lastRestock != b.lastRestock || got.restocksToday != 1 {
		t.Error("career or restocking state changed on load")
	}
	if got.pending != b.pending || got.villagerType != b.villagerType || got.age != b.age || got.foodLevel != b.foodLevel || got.finalized != b.finalized {
		t.Errorf("memories %+v, type %s, age %d, food %d, finalized %t", got.pending, got.villagerType, got.age, got.foodLevel, got.finalized)
	}
	if got.health.Health() != 25 || got.health.MaxHealth() != 36 {
		t.Errorf("health %v/%v, want 25/36", got.health.Health(), got.health.MaxHealth())
	}
	for i, want := range b.inventory.Slots() {
		if stack, err := got.inventory.Item(i); err != nil || !stack.Equal(want) {
			t.Errorf("inventory slot %d changed on load", i)
		}
	}
	if !got.offersGenerated || len(got.offers) != 1 {
		t.Fatalf("offers generated %t, count %d, want true and 1", got.offersGenerated, len(got.offers))
	}
	checkMerchantOfferNBT(t, got.offers[0], offer)
}

func checkMerchantOfferNBT(t *testing.T, actual, offer MerchantOffer) {
	t.Helper()
	for _, pair := range []struct {
		name      string
		got, want item.Stack
	}{
		{"buy", actual.Input, offer.Input},
		{"buyB", actual.SecondaryInput, offer.SecondaryInput},
		{"sell", actual.Output, offer.Output},
	} {
		if !pair.got.Equal(pair.want) {
			t.Errorf("%s stack %v, want %v", pair.name, pair.got, pair.want)
		}
	}
	actual.Input, actual.SecondaryInput, actual.Output = item.Stack{}, item.Stack{}, item.Stack{}
	offer.Input, offer.SecondaryInput, offer.Output = item.Stack{}, item.Stack{}, item.Stack{}
	if !reflect.DeepEqual(actual, offer) {
		t.Errorf("offer metadata %+v, want %+v", actual, offer)
	}
}

// BenchmarkVillagerBrainTick measures one villager Tick in a synchronous
// world. Only the subject ticks. The farming case keeps the original field
// and four stationary babies, exercising both villager-specific sensors.
func BenchmarkVillagerBrainTick(b *testing.B) {
	for _, name := range []string{"Idle", "Working", "Farming", "Gossiping"} {
		b.Run(name, func(b *testing.B) {
			dayTime, want := 3000, activityWork
			if name == "Idle" || name == "Gossiping" {
				dayTime, want = 1000, activityIdle
			}
			benchmarkVillagerWorld(b, dayTime, name == "Farming", func(tx *world.Tx, start mgl64.Vec3) {
				job := cube.PosFromVec3(start).Add(cube.Pos{1, 0, 0})
				cfg := villagerBehaviourConfig{Finalized: true}
				switch name {
				case "Working":
					tx.SetBlock(job, block.Lectern{}, nil)
					cfg.Profession, cfg.JobSite, cfg.HasJobSite = "minecraft:librarian", job, true
				case "Farming", "Gossiping":
					tx.SetBlock(job, block.Composter{}, nil)
					cfg.Profession, cfg.JobSite, cfg.HasJobSite = "minecraft:farmer", job, true
				}
				v := tx.AddEntity(villagerBenchOpts(0, start).New(entityVillagerType, cfg)).(*Villager)
				br := v.behaviour().br
				if name == "Farming" {
					for i, d := range []mgl64.Vec3{{-2, 0, -2}, {2, 0, 2}, {-2, 0, 2}, {2, 0, -2}} {
						tx.AddEntity(villagerBenchOpts(i+1, start.Add(d)).New(entityVillagerType, villagerBehaviourConfig{Age: -24000, Finalized: true}))
					}
				}
				if name == "Gossiping" {
					other := tx.AddEntity(villagerBenchOpts(1, start.Add(mgl64.Vec3{-1, 0, 0})).New(entityVillagerType, villagerBehaviourConfig{Finalized: true})).(*Villager)
					// The world clock stays fixed. Exchange gossip once, then
					// measure the ongoing social interaction during cooldown.
					v.behaviour().lastGossip, other.behaviour().lastGossip = -1200, -1200
					other.behaviour().addGossip(other.H().UUID().String(), "major_negative", 60)
					v.Tick(tx, 0)
					nearestLivingEntitySensor{}.doTick(v.behaviour().ai.Mob(v.Ent, v), br)
					br.setEntity(memInteractionTarget, other)
				}
				benchmarkVillagerTicks(b, tx, v)
				if v.behaviour().br != br || !br.isActive(want) {
					b.Error("unexpected villager brain or activity")
				}
				if name == "Farming" && (!br.has(memSecondaryJobSite) || !br.has(memVisibleVillagerBabies)) {
					b.Error("lost farmland or visible babies")
				}
				// A long run may decay the original entry even though the
				// exchange succeeded. The cooldown stamp records that exchange.
				if name == "Gossiping" && (v.behaviour().lastGossip != tx.CurrentTick() || !br.has(memInteractionTarget)) {
					b.Error("villagers did not gossip or lost their interaction target")
				}
			})
		})
	}
}

func BenchmarkWanderingTraderTick(b *testing.B) {
	benchmarkVillagerWorld(b, 3000, false, func(tx *world.Tx, start mgl64.Vec3) {
		trader := tx.AddEntity(NewWanderingTrader(villagerBenchOpts(0, start))).(*wanderingTrader)
		benchmarkVillagerTicks(b, tx, trader)
	})
}

func villagerBenchOpts(i int, pos mgl64.Vec3) world.EntitySpawnOpts {
	rng := vanilla.NewXoroshiroRandom(int64(7 + i))
	return world.EntitySpawnOpts{Position: pos, ID: uuid.NewSHA1(uuid.Nil, []byte{byte(i)}), EntityRandom: &rng}
}

func benchmarkVillagerWorld(b *testing.B, dayTime int, farm bool, run func(*world.Tx, mgl64.Vec3)) {
	world.DefaultBlockRegistry.Finalize()
	w := world.Config{
		Synchronous: true, RandomTickSpeed: -1, Seed: 17, Entities: DefaultRegistry,
		Generator: generator.NewFlat(biome.Plains{}, []world.Block{block.Grass{}, block.Dirt{}, block.Dirt{}, block.Bedrock{}}),
	}.New()
	loader := world.NewLoader(4, w, world.NopViewer{})
	b.Cleanup(func() {
		<-w.Exec(func(tx *world.Tx) { loader.Close(tx) })
		_ = w.Close()
	})
	w.SetTime(dayTime)
	w.StopTime()
	<-w.Exec(func(tx *world.Tx) {
		y := mobTickBenchGround
		start := mgl64.Vec3{.5, float64(y), .5}
		loader.Move(tx, start)
		loader.Load(tx, 81)
		for x := -9; x <= 9; x++ {
			for z := -9; z <= 9; z++ {
				if farm {
					tx.SetBlock(cube.Pos{x, y - 1, z}, block.Farmland{Hydration: 7}, nil)
				}
				if x == -5 || x == 5 || z == -5 || z == 5 {
					for i := range 3 {
						tx.SetBlock(cube.Pos{x, y + i, z}, block.Stone{}, nil)
					}
				}
			}
		}
		run(tx, start)
	})
}

func benchmarkVillagerTicks(b *testing.B, tx *world.Tx, mob world.TickerEntity) {
	const warm = 100
	for tick := range int64(warm) {
		mob.Tick(tx, tick)
	}
	// Report fractional allocations in addition to testing.B's whole allocations.
	var before, after runtime.MemStats
	b.ReportAllocs()
	runtime.ReadMemStats(&before)
	b.ResetTimer()
	for i := range b.N {
		mob.Tick(tx, int64(warm+i))
	}
	b.StopTimer()
	runtime.ReadMemStats(&after)
	b.ReportMetric(float64(after.Mallocs-before.Mallocs)/float64(b.N), "mallocs/tick")
	if mob.H().Closed() {
		b.Error("mob left the world")
	}
}

// BenchmarkVillagerTradeOffers measures the per-customer copy and discount
// calculation for an already generated set of offers.
func BenchmarkVillagerTradeOffers(b *testing.B) {
	benchmarkVillagerWorld(b, 3000, false, func(tx *world.Tx, start mgl64.Vec3) {
		cfg := villagerBehaviourConfig{Profession: "minecraft:farmer", Finalized: true, OffersGenerated: true}
		for i := range 8 {
			cfg.Offers = append(cfg.Offers, MerchantOffer{Input: item.NewStack(item.Emerald{}, 10+i), Output: item.NewStack(item.Bread{}, 3), PriceMultiplier: .125})
		}
		v := tx.AddEntity(villagerBenchOpts(0, start).New(entityVillagerType, cfg)).(*Villager)
		user := tx.AddEntity(NewVillager(villagerBenchOpts(1, start)))
		v.behaviour().addGossip(user.H().UUID().String(), "trading", 16)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			offers, err := v.MerchantOffersFor(user)
			if err != nil || len(offers) != 8 || offers[0].SpecialPrice != -2 {
				b.Error("unexpected discounted offers", err)
				break
			}
		}
	})
}

// BenchmarkVillagerGossipDecay measures a due day of decay, not the early
// return on intervening ticks. Refill in batches outside the timed region.
func BenchmarkVillagerGossipDecay(b *testing.B) {
	const batch = 64
	var villagers [batch]villagerBehaviour
	for i := range villagers {
		villagers[i].gossips = make(map[string]map[string]int)
		for j := range 16 {
			villagers[i].gossips[uuid.UUID{byte(j)}.String()] = make(map[string]int)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i%batch == 0 {
			b.StopTimer()
			for j := range villagers {
				villagers[j].lastGossipDecay = 1
				for _, entries := range villagers[j].gossips {
					entries["major_negative"], entries["minor_negative"] = 60, 40
					entries["major_positive"], entries["minor_positive"], entries["trading"] = 20, 10, 3
				}
			}
			b.StartTimer()
		}
		villagers[i%batch].tickGossip(24001)
	}
}
