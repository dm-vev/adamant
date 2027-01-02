package entity

import (
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TestBrainDataOrientedSemantics verifies activity bitmasks, expiring memory
// bitsets, mid-tick activity switches during startBehaviors, priority-ordered
// running buffer tracking, and zero-allocation ticks.
func TestBrainDataOrientedSemantics(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 63, 0}, block.Stone{}, nil)
		m := testSpawnMob(t, tx, NewZombie(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}))

		br := newBrain()
		br.register(memIsPanicking)
		br.register(memAttackCoolingDown)
		br.register(memGolemDetectedRecently)

		var order []string
		// Priority 0 core oneShot switches activity to activityWork mid-tick.
		br.addActivityWith(activityCore, []prioritizedBehavior{
			{0, &oneShot{trigger: func(m *Mob, _ int64) bool {
				if br.has(memIsPanicking) && !br.isActive(activityWork) {
					order = append(order, "core-switch")
					br.setActive(activityWork)
					return true
				}
				return false
			}}},
		}, nil, nil)

		// Idle activity (priority 1) erases memAttackCoolingDown on stop.
		br.addActivityWith(activityIdle, []prioritizedBehavior{
			{1, &behavior{
				minDuration: 10, maxDuration: 10,
				start:       func(*Mob, int64) { order = append(order, "idle-start") },
				tick:        func(*Mob, int64) { order = append(order, "idle-tick") },
				canStillUse: func(*Mob, int64) bool { return true },
			}},
		}, nil, []memoryType{memAttackCoolingDown})

		// Work activity (priority 2) should start on the very same tick core switches to it.
		br.addActivityWith(activityWork, []prioritizedBehavior{
			{2, &behavior{
				minDuration: 10, maxDuration: 10,
				start:       func(*Mob, int64) { order = append(order, "work-start") },
				tick:        func(*Mob, int64) { order = append(order, "work-tick") },
				canStillUse: func(*Mob, int64) bool { return true },
			}},
		}, nil, nil)

		// Verify expiring memories: ttl=1 survives 1 tick (becomes 0), clears on 2nd tick;
		// ttl=0 clears on 1st tick.
		br.setWithExpiry(memAttackCoolingDown, true, 1)
		br.setWithExpiry(memGolemDetectedRecently, true, 0)

		if act, ok := br.activeNonCore(); !ok || act != activityIdle {
			t.Fatalf("activeNonCore = (%v, %v), want (activityIdle, true)", act, ok)
		}

		// Tick 1: memGolemDetectedRecently expires immediately; memAttackCoolingDown decrements to 0;
		// idle starts and ticks.
		br.tick(m)
		if br.has(memGolemDetectedRecently) {
			t.Fatal("ttl=0 memory did not clear on first tick")
		}
		if !br.has(memAttackCoolingDown) || br.timeUntilExpiry(memAttackCoolingDown) != 0 {
			t.Fatalf("ttl=1 memory after 1 tick: has=%v ttl=%d", br.has(memAttackCoolingDown), br.timeUntilExpiry(memAttackCoolingDown))
		}
		if len(order) != 2 || order[0] != "idle-start" || order[1] != "idle-tick" {
			t.Fatalf("tick 1 order = %v, want [idle-start idle-tick]", order)
		}

		// Copy memory into a second brain and verify ttl and expiring bit are preserved.
		br2 := newBrain()
		br2.copyMemoryFrom(br, memAttackCoolingDown)
		if !br2.has(memAttackCoolingDown) || br2.timeUntilExpiry(memAttackCoolingDown) != 0 {
			t.Fatalf("copied memory lost value/ttl: has=%v ttl=%d", br2.has(memAttackCoolingDown), br2.timeUntilExpiry(memAttackCoolingDown))
		}
		br2.tick(m)
		if br2.has(memAttackCoolingDown) {
			t.Fatal("copied expiring memory did not expire on tick")
		}

		// Tick 2: set memIsPanicking so core-switch switches Idle -> Work mid-tick.
		// Work must start in the same tick, and both Idle (already running, priority 1)
		// and Work (newly started, priority 2) must tick in priority order.
		order = order[:0]
		br.set(memIsPanicking, true)
		br.set(memAttackCoolingDown, true) // should be erased by Idle's eraseOnStop when switching to Work!
		br.tick(m)
		if br.has(memAttackCoolingDown) {
			t.Fatal("eraseOnStop did not erase memAttackCoolingDown on activity switch")
		}
		if act, ok := br.activeNonCore(); !ok || act != activityWork {
			t.Fatalf("activeNonCore after switch = (%v, %v), want (activityWork, true)", act, ok)
		}
		want := []string{"core-switch", "work-start", "idle-tick", "work-tick"}
		if len(order) != len(want) {
			t.Fatalf("tick 2 order = %v, want %v", order, want)
		}
		for i := range want {
			if order[i] != want[i] {
				t.Fatalf("tick 2 order[%d] = %q, want %q (full=%v)", i, order[i], want[i], order)
			}
		}

		// Verify steady-state Brain.tick allocates 0 times per tick.
		br.stopAll(m)
		br.erase(memIsPanicking)
		br.tick(m) // warm up runningBuf / tickBuf / activeCache
		allocs := testing.AllocsPerRun(50, func() {
			br.tick(m)
		})
		if allocs != 0 {
			t.Fatalf("steady-state Brain.tick allocs/op = %v, want 0", allocs)
		}
	})
}

type sharedStateTestViewer struct {
	world.NopViewer
	sharedCalls int
	plainCalls  int
	lastVal     any
}

func (v *sharedStateTestViewer) ViewEntityState(world.Entity) {
	v.plainCalls++
}

func (v *sharedStateTestViewer) ViewEntityStateShared(_ world.Entity, b *world.Broadcast) {
	v.sharedCalls++
	if b.Load() == nil {
		b.Store("encoded-once")
	}
	v.lastVal = b.Load()
}

// TestEntUpdateStateUsesSharedBroadcast verifies Ent.updateState dispatches via
// world.BroadcastEntityState so EntityStateSharedViewer viewers share one Broadcast.
func TestEntUpdateStateUsesSharedBroadcast(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()

	v1 := &sharedStateTestViewer{}
	v2 := &sharedStateTestViewer{}
	l1 := world.NewLoader(2, w, v1)
	l2 := world.NewLoader(2, w, v2)

	var zh *world.EntityHandle
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 63, 0}, block.Stone{}, nil)
		l1.Move(tx, mgl64.Vec3{0.5, 64, 0.5})
		l2.Move(tx, mgl64.Vec3{0.5, 64, 0.5})
		l1.Load(tx, 25)
		l2.Load(tx, 25)
		zh = tx.AddEntity(NewZombie(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).H()
	})
	for range 3 {
		w.AdvanceTick()
		<-w.Exec(func(tx *world.Tx) {
			l1.Load(tx, 25)
			l2.Load(tx, 25)
		})
	}
	<-w.Exec(func(tx *world.Tx) {
		e, ok := zh.Entity(tx)
		if !ok {
			t.Fatal("zombie missing from world")
		}
		v1.sharedCalls, v2.sharedCalls, v1.plainCalls, v2.plainCalls = 0, 0, 0, 0
		e.(*zombie).SetNameTag("Shared")
	})
	<-w.Exec(func(tx *world.Tx) {
		l1.Close(tx)
		l2.Close(tx)
	})

	if v1.sharedCalls != 1 || v2.sharedCalls != 1 {
		t.Fatalf("sharedCalls = (%d, %d), want (1, 1)", v1.sharedCalls, v2.sharedCalls)
	}
	if v1.plainCalls != 0 || v2.plainCalls != 0 {
		t.Fatalf("plainCalls = (%d, %d), want (0, 0)", v1.plainCalls, v2.plainCalls)
	}
	if v1.lastVal != "encoded-once" || v2.lastVal != "encoded-once" {
		t.Fatalf("broadcast value = (%v, %v), want encoded-once", v1.lastVal, v2.lastVal)
	}
}

func TestAIPlayerSensorOrderAndReset(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.SetDifficulty(world.DifficultyHard)
	w.Do(func(tx *world.Tx) {
		m := testSpawnMob(t, tx, NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}))
		m.AI.FollowRange = 8
		add := func(dx float64, mode world.GameMode) *world.EntityHandle {
			opts := world.EntitySpawnOpts{Position: m.data.Pos.Add(mgl64.Vec3{dx, 0, 0})}
			return tx.AddEntity(opts.New(pushPlayerStubType{}, pushStubConfig{state: &pushStubState{mode: mode}})).H()
		}
		// Exceed the local sort buffer. Equal distances must preserve the
		// order in which PlayersNear yields players, even across cells.
		for i := range 18 {
			add(float64(4-8*(i%2)), world.GameModeSurvival)
		}
		creative := add(2, world.GameModeCreative)
		add(1, world.GameModeSpectator)
		add(8, world.GameModeSurvival)
		var tied []*world.EntityHandle
		for p := range tx.PlayersNear(m.data.Pos, 8) {
			if m.DistanceToSqr(p) == 16 {
				tied = append(tied, p.H())
			}
		}
		s := playerSensor{}
		br := newBrain(s)
		s.doTick(m, br)
		all, _ := br.get(memNearestPlayers)
		attackable, _ := br.get(memNearestVisibleAttackablePlayers)
		visible, _ := br.get(memNearestVisiblePlayer)
		attack, _ := br.get(memNearestVisibleAttackablePlayer)
		if len(tied) != 18 || visible != creative || attack != tied[0] {
			t.Fatalf("wrong nearest players (tied=%d, visible creative=%t)", len(tied), visible == creative)
		}
		if !slices.Equal(all.([]*world.EntityHandle), append([]*world.EntityHandle{creative}, tied...)) ||
			!slices.Equal(attackable.([]*world.EntityHandle), tied) {
			t.Fatal("player order or filtering changed")
		}
		// Shrink to one visible creative player, then to an empty scan. Old
		// snapshots must stay intact while all obsolete memories disappear.
		m.AI.FollowRange = 3
		s.doTick(m, br)
		remaining, _ := br.get(memNearestPlayers)
		if !slices.Equal(remaining.([]*world.EntityHandle), []*world.EntityHandle{creative}) ||
			br.has(memNearestVisibleAttackablePlayer) || br.has(memNearestVisibleAttackablePlayers) {
			t.Fatal("creative-only scan retained attack targets")
		}
		m.AI.FollowRange = 1
		s.doTick(m, br)
		if !slices.Equal(all.([]*world.EntityHandle), append([]*world.EntityHandle{creative}, tied...)) ||
			!slices.Equal(attackable.([]*world.EntityHandle), tied) {
			t.Fatal("later scans mutated the earlier player lists")
		}
		for _, mem := range s.requires() {
			if br.has(mem) {
				t.Errorf("empty scan kept memory %d", mem)
			}
		}
	})
}

func TestAITransportChestSelection(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		m, _ := mobOf(tx.AddEntity(NewCopperGolem(world.EntitySpawnOpts{Position: mgl64.Vec3{-.5, 64, .5}})))
		tr := transportItems{horizontal: 32, vertical: 8, source: func(world.Block) bool { return true }}
		// The nearest in-range chest lies on the negative chunk boundary.
		pos := cube.Pos{-33, 64, -32}
		tx.SetBlock(pos, block.NewChest(), nil)
		tx.SetBlock(cube.Pos{32, 64, 0}, block.NewChest(), nil)
		tx.SetBlock(cube.Pos{-1, 73, 0}, block.NewChest(), nil)
		target, ok := tr.findTarget(m)
		if !ok || target.pos != pos {
			t.Fatalf("got %v, found=%v, want %v", target.pos, ok, pos)
		}
		target.chest = block.NewChest().WithChestState(nil, pos, "left").(transportChest)
		pair, _ := target.chest.PairedWith(pos)
		tx.SetBlock(pair, block.NewChest(), nil)
		seen := map[globalPos]struct{}{{dim: w.Dimension(), pos: pair}: {}}
		if !tr.alreadyVisited(m, target, seen, nil) || !tr.alreadyVisited(m, target, nil, seen) {
			t.Fatal("ignored visited or unreachable second half")
		}
		var order []cube.Pos
		tr.shouldQueue = func(_ *Mob, c transportTarget) bool {
			order = append(order, c.pos)
			return c.pos == pair
		}
		if !tr.anotherMobInteracting(m, target) || !slices.Equal(order, []cube.Pos{pos, pair}) {
			t.Fatalf("unexpected queue checks %v", order)
		}
		inv := inventory.New(54, nil)
		held := item.NewStack(block.Cobblestone{}, 3)
		if !inventoryEmpty(inv) || inventoryHasSameItem(inv, held) {
			t.Fatal("unexpected contents of empty chest")
		}
		if err := inv.SetItem(53, held.WithCustomName("test")); err != nil {
			t.Fatal(err)
		}
		if inventoryEmpty(inv) || !inventoryHasSameItem(inv, held) || inventoryHasSameItem(inv, item.NewStack(block.Stone{}, 1)) {
			t.Fatal("inventory matching must use the item name alone")
		}
	})
}

func TestAIPrefetchRetainedRangedTarget(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		m := testSpawnMob(t, tx, NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}}))
		target := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{10.5, 64, .5}}))
		goal := newRangedAttackGoal(1, 20, 4, nil)
		m.AddGoal(1, goal)
		m.AI.target = target.H()
		m.AI.Goals.Tick(m)
		goal.target = target.H()
		m.AI.target = nil
		pos, reach, ok := m.AI.selectPrefetchTarget(m.Ent, tx.NewReadView(), tx.CurrentTick())
		if !ok || reach != 1 || pos != cube.PosFromVec3(target.Position()) {
			t.Fatalf("lost retained target, got %v reach=%d ok=%v", pos, reach, ok)
		}
	})
}

func TestAILivingResolution(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		m, _ := mobOf(tx.AddEntity(NewCopperGolem(world.EntitySpawnOpts{})))
		first := tx.AddEntity(NewCow(world.EntitySpawnOpts{})).H()
		last := tx.AddEntity(NewCow(world.EntitySpawnOpts{})).H()
		missing := NewCow(world.EntitySpawnOpts{})
		br := m.brain()
		br.set(memNearestLivingEntities, []*world.EntityHandle{missing, first, missing, last})
		if got := nearestLiving(m); len(got) != 2 || got[0].H() != first || got[1].H() != last {
			t.Fatal("missing handles changed living entity order")
		}
		br.set(memNearestLivingEntities, []*world.EntityHandle{missing})
		if nearestLiving(m) != nil {
			t.Fatal("expected nil when all handles are stale")
		}
	})
}

func TestAILivingScanSnapshots(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		m, _ := mobOf(tx.AddEntity(NewCopperGolem(world.EntitySpawnOpts{Position: mgl64.Vec3{.5, 64, .5}})))
		m.AI.FollowRange = 8
		add := func(x float64) world.Entity {
			return tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{x, 64, .5}}))
		}
		far, near := add(6), add(2)
		s := nearestLivingEntitySensor{}
		br := m.brain()
		s.doTick(m, br)
		old := visibleLiving(m)
		resolved := nearestLiving(m)
		tx.RemoveEntity(near)
		if got := nearestLiving(m); len(got) != 1 || got[0].H() != far.H() {
			t.Fatal("removed neighbour was resolved from old handles")
		}
		s.doTick(m, br)
		if got := visibleLiving(m); got == old || !slices.Equal(got.entities, []*world.EntityHandle{far.H()}) {
			t.Fatal("rescan retained stale visible handles")
		}
		tx.RemoveEntity(far)
		s.doTick(m, br)
		if br.has(memNearestLivingEntities) || len(visibleLiving(m).entities) != 0 {
			t.Fatal("empty scan retained neighbours")
		}
		if !slices.Equal(old.entities, []*world.EntityHandle{near.H(), far.H()}) ||
			len(resolved) != 2 || resolved[0].H() != near.H() || resolved[1].H() != far.H() {
			t.Fatal("reusing scan scratch changed an earlier snapshot")
		}
	})
}

func TestAIPrefetchColumnBoundary(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		fillFlatFloor(tx, 13, 17, 6, 10, 63, block.Stone{})
		var c collisionPrefetch
		c.read(tx.NewReadView(), cube.Box(14, 63, 7, 16, 66, 9))
		// The extra quarter block reaches exactly the exclusive upper bound.
		edge := cube.Box(14.5, 63.5, 7.5, 15.75, 65.5, 8.5)
		if boxes, ok := c.boxesAround(tx, edge, nil); !ok || len(boxes) != 4 {
			t.Fatalf("boundary read got %d boxes, hit=%v", len(boxes), ok)
		}
		beyond := cube.Box(14.5, 63.5, 7.5, 15.751, 65.5, 8.5)
		if _, ok := c.boxesAround(tx, beyond, nil); ok || !c.ok {
			t.Fatal("out-of-range query should miss without invalidating the cache")
		}
		// Models can depend on the adjacent column even when the query ends at x=16.
		tx.SetBlock(cube.Pos{16, 64, 8}, block.Stone{}, nil)
		if _, ok := c.boxesAround(tx, edge, nil); ok || c.ok {
			t.Fatal("neighbouring column mutation did not invalidate prefetched boxes")
		}
	})
}

func TestBrainRunningOrderAcrossStops(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		m, _ := mobOf(tx.AddEntity(NewCopperGolem(world.EntitySpawnOpts{})))
		br := newBrain()
		m.Self.(*CopperGolem).b().br = br
		var calls []int
		// Four behaviours stop on the first tick and rejoin in priority
		// order on the third. Both surviving and restarting groups must tick once.
		phase := 0
		for i := 11; i >= 0; i-- {
			br.addActivity(activityCore, i, &behavior{
				noTimeout:   true,
				checkExtra:  func(*Mob) bool { return phase != 1 || i%3 != 0 },
				canStillUse: func(*Mob, int64) bool { return phase != 0 || i%3 != 0 },
				tick:        func(*Mob, int64) { calls = append(calls, i) },
				stop:        func(*Mob, int64) { calls = append(calls, -i-1) },
			})
		}
		for step, want := range [][]int{
			{-1, 1, 2, -4, 4, 5, -7, 7, 8, -10, 10, 11},
			{1, 2, 4, 5, 7, 8, 10, 11},
			{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
		} {
			phase, calls = step, calls[:0]
			br.tick(m)
			if !slices.Equal(calls, want) {
				t.Fatalf("tick %d calls %v, want %v", step, calls, want)
			}
		}
	})
}

func TestAITransportInventoryEdges(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: DefaultRegistry}.New()
	defer w.Close()
	w.Do(func(tx *world.Tx) {
		m, _ := mobOf(tx.AddEntity(NewCopperGolem(world.EntitySpawnOpts{})))
		var tr transportItems
		carrier := m.Behaviour().(transportCarrier)
		held := item.NewStack(block.Cobblestone{}, 5)
		empty := inventory.New(27, nil)
		for _, inv := range []*inventory.Inventory{{}, empty} {
			carrier.setTransportHeld(item.Stack{})
			if tr.reachedInteraction(m, inv) != transportPickupNoItem {
				t.Fatal("empty inventory offered a pickup")
			}
			carrier.setTransportHeld(held)
			if tr.reachedInteraction(m, inv) != transportPlaceItem || inventoryHasSameItem(inv, held) {
				t.Fatal("empty inventory must accept placement without claiming a match")
			}
		}
		full := inventory.New(27, nil)
		for i := range full.Size() {
			if err := full.SetItem(i, item.NewStack(block.Stone{}, 64)); err != nil {
				t.Fatal(err)
			}
		}
		if tr.reachedInteraction(m, full) != transportPlaceNoItem {
			t.Fatal("full chest of different items accepted a match")
		}
		// A name match permits the interaction even if there is no room.
		if err := full.SetItem(26, item.NewStack(block.Cobblestone{}, 64)); err != nil {
			t.Fatal(err)
		}
		if tr.reachedInteraction(m, full) != transportPlaceItem {
			t.Fatal("missing match in final full slot")
		}
		tr.putDownItem(m, full)
		if got := carrier.transportHeld(); got.Count() != held.Count() || !got.Comparable(held) {
			t.Fatal("full inventory consumed held items")
		}
	})
}
