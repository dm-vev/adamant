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
	offer := MerchantOffer{
		Input: item.NewStack(item.Emerald{}, 3), SecondaryInput: item.NewStack(item.Wheat{}, 6),
		Output: item.NewStack(item.Bread{}, 4), Uses: 2, MaxUses: 12, XP: 7, RewardXP: true,
		Demand: 5, SpecialPrice: -2, Tier: 3, PriceMultiplier: .125,
	}
	b := villagerBehaviourConfig{
		Profession: "minecraft:farmer", Level: 4, XP: 160,
		Offers: []MerchantOffer{offer}, OffersGenerated: true,
		LastGossipDecay: 200, LastRestock: 340, RestocksToday: 1,
	}.New()
	b.addGossip(target, "major_positive", 20)
	b.addGossip(target, "minor_negative", 8)
	b.addGossip("fedcba98-7654-4321-89ab-0123456789ab", "trading", 6)
	tags := villagerArchNBT(t, entityVillagerType.EncodeNBT(&world.EntityData{Data: b}))
	var loaded world.EntityData
	entityVillagerType.DecodeNBT(tags, &loaded)
	got := loaded.Data.(*villagerBehaviour)
	if !reflect.DeepEqual(got.gossips, b.gossips) || got.lastGossipDecay != 200 || got.reputation(target) != 92 {
		t.Errorf("gossip after load %v, decay tick %d, reputation %d", got.gossips, got.lastGossipDecay, got.reputation(target))
	}
	if got.profession != b.profession || got.level != 4 || got.xp != 160 || got.lastRestock != 340 || got.restocksToday != 1 {
		t.Error("career or restocking state changed on load")
	}
	if !got.offersGenerated || len(got.offers) != 1 {
		t.Fatalf("offers generated %t, count %d, want true and 1", got.offersGenerated, len(got.offers))
	}
	actual := got.offers[0]
	for _, pair := range []struct {
		name      string
		got, want item.Stack
	}{
		{"buy", actual.Input, offer.Input},
		{"buyB", actual.SecondaryInput, offer.SecondaryInput},
		{"sell", actual.Output, offer.Output},
	} {
		if pair.got.Count() != pair.want.Count() || !pair.got.Comparable(pair.want) {
			t.Errorf("%s stack %v, want %v", pair.name, pair.got, pair.want)
		}
	}
	actual.Input, actual.SecondaryInput, actual.Output = item.Stack{}, item.Stack{}, item.Stack{}
	offer.Input, offer.SecondaryInput, offer.Output = item.Stack{}, item.Stack{}, item.Stack{}
	if !reflect.DeepEqual(actual, offer) {
		t.Errorf("offer metadata %+v, want %+v", actual, offer)
	}
}

// BenchmarkVillagerBrainTick measures one farmer Tick after warm-up. Four
// stationary babies and the field keep both villager sensors exercised.
// The synchronous world stays at work time throughout the measurement.
func BenchmarkVillagerBrainTick(b *testing.B) {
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
	w.SetTime(3000)
	w.StopTime()
	<-w.Exec(func(tx *world.Tx) {
		y := mobTickBenchGround
		start := mgl64.Vec3{.5, float64(y), .5}
		loader.Move(tx, start)
		loader.Load(tx, 81)
		for x := -9; x <= 9; x++ {
			for z := -9; z <= 9; z++ {
				tx.SetBlock(cube.Pos{x, y - 1, z}, block.Farmland{Hydration: 7}, nil)
				if x == -5 || x == 5 || z == -5 || z == 5 {
					for i := range 3 {
						tx.SetBlock(cube.Pos{x, y + i, z}, block.Stone{}, nil)
					}
				}
			}
		}
		job := cube.Pos{1, y, 0}
		tx.SetBlock(job, block.Composter{}, nil)
		add := func(i int, pos mgl64.Vec3, c villagerBehaviourConfig) *Villager {
			rng := vanilla.NewXoroshiroRandom(int64(7 + i))
			opts := world.EntitySpawnOpts{Position: pos, ID: uuid.NewSHA1(uuid.Nil, []byte{byte(i)}), EntityRandom: &rng}
			return tx.AddEntity(opts.New(entityVillagerType, c)).(*Villager)
		}
		v := add(0, start, villagerBehaviourConfig{Profession: "minecraft:farmer", JobSite: job, HasJobSite: true, Finalized: true})
		for i, d := range []mgl64.Vec3{{-2, 0, -2}, {2, 0, 2}, {-2, 0, 2}, {2, 0, -2}} {
			add(i+1, start.Add(d), villagerBehaviourConfig{Age: -24000, Finalized: true})
		}
		const warm = 100
		for tick := range int64(warm) {
			v.Tick(tx, tick)
		}
		br := v.behaviour().br
		if !br.isActive(activityWork) || !br.has(memSecondaryJobSite) || !br.has(memVisibleVillagerBabies) {
			b.Errorf("unexpected farmer state work=%t farmland=%t babies=%t", br.isActive(activityWork), br.has(memSecondaryJobSite), br.has(memVisibleVillagerBabies))
			return
		}
		// Report fractional allocations as well as testing.B’s whole allocations per operation.
		var before, after runtime.MemStats
		b.ReportAllocs()
		runtime.ReadMemStats(&before)
		b.ResetTimer()
		for i := range b.N {
			v.Tick(tx, int64(warm+i))
		}
		b.StopTimer()
		runtime.ReadMemStats(&after)
		b.ReportMetric(float64(after.Mallocs-before.Mallocs)/float64(b.N), "mallocs/tick")
		if v.behaviour().br != br || !br.isActive(activityWork) || !br.has(memSecondaryJobSite) || !br.has(memVisibleVillagerBabies) {
			b.Error("lost work, farmland, or visible babies")
		}
	})
}
