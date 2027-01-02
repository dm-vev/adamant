package entity

import (
	"math"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// villagerWorkPackage ports VillagerGoalPackages.getWorkPackage.
func villagerWorkPackage(b *villagerBehaviour, speed float64) []prioritizedBehavior {
	farmer := b.profession == "minecraft:farmer"
	harvest, bonemeal := 5, 7
	if farmer {
		harvest, bonemeal = 2, 4
	}
	return []prioritizedBehavior{
		villagerMinimalLook(),
		{5, newRunOne(nil,
			weightedBehavior{newWorkAtPoi(b, farmer), 7},
			weightedBehavior{newStrollAroundPoi(memJobSite, float64(float32(.4)), 4), 2},
			weightedBehavior{newStrollToPoi(memJobSite, float64(float32(.4)), 1, 10), 5},
			weightedBehavior{newStrollToPoiList(memSecondaryJobSite, speed, 1, 6, memJobSite), 5},
			weightedBehavior{newHarvestFarmland(b), harvest},
			weightedBehavior{newUseBonemeal(b), bonemeal},
		)},
		{10, newShowTradesToPlayer(b, 400, 1600)},
		{10, newSetLookAndInteract(isPlayerType, 4)},
		{2, newSetWalkTargetFromBlockMemory(b, memJobSite, speed, 9, 100, 1200)},
		{3, newGiveGiftToHero(b, 100)},
		{99, newUpdateActivityFromSchedule(b)},
	}
}

func villagerProfessionForWorkstation(poi string) string {
	switch poi {
	case "minecraft:blast_furnace":
		return "minecraft:armorer"
	case "minecraft:smoker":
		return "minecraft:butcher"
	case "minecraft:cartography_table":
		return "minecraft:cartographer"
	case "minecraft:brewing_stand":
		return "minecraft:cleric"
	case "minecraft:composter":
		return "minecraft:farmer"
	case "minecraft:barrel":
		return "minecraft:fisherman"
	case "minecraft:fletching_table":
		return "minecraft:fletcher"
	case "minecraft:cauldron":
		return "minecraft:leatherworker"
	case "minecraft:lectern":
		return "minecraft:librarian"
	case "minecraft:stonecutter":
		return "minecraft:mason"
	case "minecraft:loom":
		return "minecraft:shepherd"
	case "minecraft:smithing_table":
		return "minecraft:toolsmith"
	case "minecraft:grindstone":
		return "minecraft:weaponsmith"
	default:
		return ""
	}
}

// villagerJobSiteProfession returns the profession whose job site a POI is.
func villagerJobSiteProfession(poi world.POI) string {
	if poi.Kind != world.Workstation {
		return ""
	}
	if strings.HasSuffix(poi.Type, "cauldron") {
		return "minecraft:leatherworker"
	}
	return villagerProfessionForWorkstation(poi.Type)
}

// villagerHeldJobSite ports VillagerProfession.heldJobSite.
func villagerHeldJobSite(profession string, poi world.POI) bool {
	p := villagerJobSiteProfession(poi)
	return p != "" && p == profession
}

// villagerAcquirableJobSite ports VillagerProfession.acquirableJobSite: an
// unemployed villager takes any job site, others only their own.
func villagerAcquirableJobSite(profession string, poi world.POI) bool {
	switch profession {
	case "minecraft:nitwit":
		return false
	case "minecraft:none":
		return villagerJobSiteProfession(poi) != ""
	}
	return villagerHeldJobSite(profession, poi)
}

// newPoiCompetitorScan ports PoiCompetitorScan: of the villagers near that
// claim the same job site, the one with the most experience keeps it.
func newPoiCompetitorScan(b *villagerBehaviour) *oneShot {
	var nextCheck int64
	return newOneShot([]memoryCondition{{memJobSite, memPresent}, {memNearestLivingEntities, memPresent}}, func(m *Mob, br *brain, time int64) bool {
		if time < nextCheck && nextCheck-time <= 20 {
			return false
		}
		nextCheck = time + 20
		v, _ := br.get(memJobSite)
		site := v.(globalPos)
		poi, ok := m.tx.POIs().At(site.pos)
		if !ok {
			return true
		}
		winner := m.Self.(*Villager)
		for _, e := range nearestLiving(m) {
			other, ok := e.(*Villager)
			if !ok || e.H() == m.H() || other.Dead() {
				continue
			}
			ov, has := other.behaviour().br.get(memJobSite)
			if !has || ov.(globalPos) != site || !villagerHeldJobSite(other.behaviour().profession, poi) {
				continue
			}
			loser := winner
			if winner.behaviour().xp > other.behaviour().xp {
				loser = other
			} else {
				winner = other
			}
			loser.behaviour().br.erase(memJobSite)
		}
		return true
	})
}

// newGoToPotentialJobSite ports GoToPotentialJobSite: a villager walks to the
// job site it found for up to a minute, then gives it up.
func newGoToPotentialJobSite(b *villagerBehaviour, speed float64) *behavior {
	return &behavior{
		entry:       []memoryCondition{{memPotentialJobSite, memPresent}},
		minDuration: 1200, maxDuration: 1200,
		checkExtra: func(m *Mob) bool {
			act, ok := m.brain().activeNonCore()
			return !ok || act == activityIdle || act == activityWork || act == activityPlay
		},
		canStillUse: func(m *Mob, _ int64) bool { return m.brain().has(memPotentialJobSite) },
		tick: func(m *Mob, _ int64) {
			if pos, ok := villagerPoi(m, memPotentialJobSite); ok {
				setWalkAndLookTarget(m, newBlockPosTracker(pos), speed, 1)
			}
		},
		stop: func(m *Mob, _ int64) {
			if pos, ok := villagerPoi(m, memPotentialJobSite); ok {
				m.tx.POIs().Release(pos, m.H().UUID())
			}
			m.brain().erase(memPotentialJobSite)
		},
	}
}

// newYieldJobSite ports YieldJobSite: an unemployed villager hands the job
// site it found to a nearby villager of its profession that wants it.
func newYieldJobSite(b *villagerBehaviour, speed float64) *oneShot {
	var nextCheck int64
	return newOneShot([]memoryCondition{{memPotentialJobSite, memPresent}, {memJobSite, memAbsent}, {memNearestLivingEntities, memPresent},
		{memWalkTarget, memRegistered}, {memLookTarget, memRegistered}}, func(m *Mob, br *brain, time int64) bool {
		if time < nextCheck && nextCheck-time <= 20 {
			return false
		}
		nextCheck = time + 20
		if b.age < 0 || b.profession != "minecraft:none" {
			return false
		}
		pos, _ := villagerPoi(m, memPotentialJobSite)
		poi, ok := m.tx.POIs().At(pos)
		if !ok {
			return true
		}
		for _, e := range nearestLiving(m) {
			other, ok := e.(*Villager)
			if !ok || e.H() == m.H() || other.Dead() || !villagerWantsJobSite(other, poi, pos) {
				continue
			}
			br.erase(memWalkTarget)
			br.erase(memLookTarget)
			br.erase(memPotentialJobSite)
			ob := other.behaviour()
			if !ob.br.has(memJobSite) {
				om := ob.ai.Mob(other.Ent, other)
				setWalkAndLookTarget(om, newBlockPosTracker(pos), speed, 1)
				ob.br.set(memPotentialJobSite, globalPos{dim: m.tx.World().Dimension(), pos: pos})
				// The ticket moves to the villager it is handed to.
				m.tx.POIs().Release(pos, m.H().UUID())
				m.tx.POIs().Claim(pos, other.H().UUID())
			}
			break
		}
		return true
	})
}

// villagerWantsJobSite ports YieldJobSite.nearbyWantsJobsite.
func villagerWantsJobSite(v *Villager, poi world.POI, pos cube.Pos) bool {
	b := v.behaviour()
	if b.br.has(memPotentialJobSite) || !villagerHeldJobSite(b.profession, poi) {
		return false
	}
	if site, ok := b.br.get(memJobSite); ok {
		return site.(globalPos).pos == pos
	}
	m := b.ai.Mob(v.Ent, v)
	path := m.AI.nav.CreatePath(m, pos, villagerPoiRange(poi))
	return path != nil && path.CanReach()
}

// newAssignProfessionFromJobSite ports AssignProfessionFromJobSite: a
// villager at its potential job site takes it and, unemployed, the
// profession of it.
func newAssignProfessionFromJobSite(b *villagerBehaviour) *oneShot {
	return newOneShot([]memoryCondition{{memPotentialJobSite, memPresent}, {memJobSite, memRegistered}}, func(m *Mob, br *brain, _ int64) bool {
		v, _ := br.get(memPotentialJobSite)
		site := v.(globalPos)
		if site.pos.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 4 {
			return false
		}
		br.erase(memPotentialJobSite)
		br.set(memJobSite, site)
		if b.profession != "minecraft:none" {
			return true
		}
		if poi, ok := m.tx.POIs().At(site.pos); ok {
			if p := villagerJobSiteProfession(poi); p != "" {
				m.Self.(*Villager).SetProfession(p)
				b.refreshBrain(m)
			}
		}
		return true
	})
}

// newResetProfession ports ResetProfession: a villager that lost its job
// site before ever trading loses its profession.
func newResetProfession(b *villagerBehaviour) *oneShot {
	return newOneShot([]memoryCondition{{memJobSite, memAbsent}}, func(m *Mob, _ *brain, _ int64) bool {
		if b.profession == "minecraft:none" || b.profession == "minecraft:nitwit" || b.xp != 0 || b.level > 1 {
			return false
		}
		m.Self.(*Villager).SetProfession("minecraft:none")
		b.refreshBrain(m)
		return true
	})
}

// newWorkAtPoi ports WorkAtPoi and WorkAtComposter: every fifteen seconds or
// so a villager at its job site works at it and restocks its trades. A
// farmer makes bread and composts its spare seeds.
func newWorkAtPoi(b *villagerBehaviour, composter bool) *behavior {
	var lastCheck int64
	atSite := func(m *Mob) bool {
		pos, ok := villagerPoi(m, memJobSite)
		return ok && pos.Vec3Centre().Sub(m.data.Pos).LenSqr() < 1.73*1.73
	}
	return &behavior{
		entry: []memoryCondition{{memJobSite, memPresent}, {memLookTarget, memRegistered}},
		checkExtra: func(m *Mob) bool {
			time := m.tx.CurrentTick()
			if time-lastCheck < 300 || m.Random().NextInt(2) != 0 {
				return false
			}
			lastCheck = time
			return atSite(m)
		},
		canStillUse: func(m *Mob, _ int64) bool { return m.brain().has(memJobSite) && atSite(m) },
		start: func(m *Mob, time int64) {
			br := m.brain()
			br.set(memLastWorkedAtPoi, time)
			pos, _ := villagerPoi(m, memJobSite)
			br.set(memLookTarget, newBlockPosTracker(pos))
			if composter {
				if c, ok := m.tx.Block(pos).(block.Composter); ok {
					b.makeBread(m)
					b.compostItems(m, pos, c)
				}
			}
			v := m.Self.(*Villager)
			if v.shouldRestock(m.tx) {
				v.restock()
			}
		},
	}
}

// shouldRestock ports Villager.shouldRestock: a villager restocks twice a
// day at most, two minutes apart, when a trade was used.
func (v *Villager) shouldRestock(tx *world.Tx) bool {
	b := v.behaviour()
	now := tx.CurrentTick()
	newDay := now > b.lastRestock+12000
	day := int64(tx.World().Time() / 24000)
	newDay = newDay || b.restockCheckDay > 0 && day > b.restockCheckDay
	b.restockCheckDay = day
	if newDay {
		b.lastRestock = now
		b.restocksToday = 0
	}
	allowed := b.restocksToday == 0 || b.restocksToday < 2 && now > b.lastRestock+2400
	if !allowed {
		return false
	}
	for _, o := range b.offers {
		if o.Uses > 0 {
			return true
		}
	}
	return false
}

// restock ports Villager.restock: the demand of every trade updates and its
// uses reset.
func (v *Villager) restock() {
	b := v.behaviour()
	for i := range b.offers {
		o := &b.offers[i]
		o.Demand = max(0, o.Demand+o.Uses-(o.MaxUses-o.Uses))
		o.Uses = 0
	}
	if v.tx != nil {
		b.lastRestock = v.tx.CurrentTick()
	}
	b.restocksToday++
}

// compostItems ports WorkAtComposter.compostItems: a farmer empties a full
// composter and fills it with the seeds it has beyond ten of a kind, twenty
// at most.
func (b *villagerBehaviour) compostItems(m *Mob, pos cube.Pos, c block.Composter) {
	if c.Level == 8 {
		c.Level = 0
		m.tx.SetBlock(pos, c, nil)
		m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos.Vec3Centre().Add(mgl64.Vec3{0, .5})}, item.NewStack(item.BoneMeal{}, 1)))
		m.tx.PlaySound(pos.Vec3(), sound.ComposterEmpty{})
	}
	compostable := []string{"minecraft:wheat_seeds", "minecraft:beetroot_seeds"}
	seen := make([]int, len(compostable))
	left := 20
	slots := b.inventory.Slots()
	for i := len(slots) - 1; i >= 0 && left > 0; i-- {
		s := slots[i]
		if s.Empty() {
			continue
		}
		name, _ := s.Item().EncodeItem()
		k := slices.Index(compostable, name)
		if k < 0 {
			continue
		}
		seen[k] += s.Count()
		use := min(seen[k]-10, left, s.Count())
		if use <= 0 {
			continue
		}
		left -= use
		for range use {
			c, _ = m.tx.Block(pos).(block.Composter)
			if c.Level >= 7 {
				return
			}
			used := c.Fill(s, pos, m.tx)
			s = s.Grow(-1)
			_ = b.inventory.SetItem(i, s)
			if !used {
				return
			}
			if c2, ok := m.tx.Block(pos).(block.Composter); ok && c2.Level == 7 {
				return
			}
		}
	}
}

// newUseBonemeal ports UseBonemeal: a farmer with bone meal fertilises the
// growing crops around it for four seconds.
func newUseBonemeal(b *villagerBehaviour) *behavior {
	var (
		next, last int64
		worked     int
		crop       *cube.Pos
	)
	pickNext := func(m *Mob) {
		crop = nil
		count := 0
		for x := -1; x <= 1; x++ {
			for y := -1; y <= 1; y++ {
				for z := -1; z <= 1; z++ {
					p := m.BlockPos().Add(cube.Pos{x, y, z})
					if c, ok := m.tx.Block(p).(block.Crop); ok && c.GrowthStage() < 7 {
						count++
						if m.Random().NextInt(int32(count)) == 0 {
							pos := p
							crop = &pos
						}
					}
				}
			}
		}
	}
	setTarget := func(m *Mob) {
		if crop == nil {
			return
		}
		br := m.brain()
		br.set(memLookTarget, newBlockPosTracker(*crop))
		br.set(memWalkTarget, walkTarget{target: newBlockPosTracker(*crop), speed: villagerSpeed, closeEnough: 1})
	}
	return &behavior{
		entry: []memoryCondition{{memLookTarget, memAbsent}, {memWalkTarget, memAbsent}},
		checkExtra: func(m *Mob) bool {
			tick := int64(b.ai.tickCount)
			if tick%10 != 0 || last != 0 && last+160 > tick {
				return false
			}
			if villagerItemCount(b.inventory.Slots(), "minecraft:bone_meal") <= 0 {
				return false
			}
			pickNext(m)
			return crop != nil
		},
		canStillUse: func(*Mob, int64) bool { return worked < 80 && crop != nil },
		start: func(m *Mob, time int64) {
			setTarget(m)
			b.setHeld(m, item.NewStack(item.BoneMeal{}, 1))
			next, worked = time, 0
		},
		stop: func(m *Mob, _ int64) {
			b.setHeld(m, item.Stack{})
			last = int64(b.ai.tickCount)
		},
		tick: func(m *Mob, time int64) {
			if time < next || crop.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 1 {
				return
			}
			if villagerItemCount(b.inventory.Slots(), "minecraft:bone_meal") > 0 {
				if bm, ok := m.tx.Block(*crop).(item.BoneMealAffected); ok && bm.BoneMeal(*crop, m.tx) != item.BoneMealResultNone {
					removeInventoryItems(b.inventory, "minecraft:bone_meal", 1)
					pickNext(m)
					setTarget(m)
					next = time + 40
				}
			}
			worked++
		},
	}
}

func newSetWalkTargetFromBlockMemoryAny(mem memoryType, speed float64, closeEnough, tooFar, tooLong int) *oneShot {
	return newSetWalkTargetFromBlockMemory(nil, mem, speed, closeEnough, tooFar, tooLong)
}

// newSetWalkTargetFromBlockMemory ports SetWalkTargetFromBlockMemory: a
// villager walks to the POI it remembers, towards it while it is far, and
// gives it up when it has not reached it for too long.
func newSetWalkTargetFromBlockMemory(_ *villagerBehaviour, mem memoryType, speed float64, closeEnough, tooFar, tooLong int) *oneShot {
	var failedTries int
	return newOneShot([]memoryCondition{{memCantReachWalkTargetSince, memRegistered}, {memWalkTarget, memAbsent}, {mem, memPresent}}, func(m *Mob, br *brain, time int64) bool {
		v, _ := br.get(mem)
		target := v.(globalPos)
		giveUp := func() {
			failedTries = 0
			villagerOf(m).releasePoi(m, mem)
			br.erase(mem)
			br.set(memCantReachWalkTargetSince, time)
		}
		since, cant := br.get(memCantReachWalkTargetSince)
		if target.dim != m.tx.World().Dimension() || cant && time-since.(int64) > int64(tooLong) {
			giveUp()
			return true
		}
		switch d := manhattan(target.pos, m.BlockPos()); {
		case d > tooFar:
			var towards mgl64.Vec3
			found := false
			for tries := 0; !found || manhattan(cube.PosFromVec3(towards), m.BlockPos()) > tooFar; {
				towards, found = defaultRandomPosTowards(m, 15, 7, target.pos.Vec3Middle(), math.Pi/2)
				tries++
				failedTries++
				if failedTries >= 1000 {
					giveUp()
					return true
				}
				if tries >= 16 {
					return false
				}
			}
			failedTries = 0
			br.set(memWalkTarget, walkTarget{target: newVecTracker(towards), speed: speed, closeEnough: closeEnough})
		case d > closeEnough:
			failedTries = 0
			br.set(memWalkTarget, walkTarget{target: newBlockPosTracker(target.pos), speed: speed, closeEnough: closeEnough})
		}
		return true
	})
}

// newLookAndFollowTradingPlayerSink ports LookAndFollowTradingPlayerSink: a
// villager trading with a player walks up to and looks at them.
func newLookAndFollowTradingPlayerSink(b *villagerBehaviour, speed float64) *behavior {
	trader := func(m *Mob) world.Entity {
		if b.trading.user == nil {
			return nil
		}
		p, ok := b.trading.user.Entity(m.tx)
		if !ok {
			return nil
		}
		return p
	}
	valid := func(m *Mob) bool {
		p := trader(m)
		return m.Alive() && p != nil && !m.InWater() && !m.HurtRecently() && m.DistanceToSqr(p) <= 16
	}
	follow := func(m *Mob) {
		p := trader(m)
		br := m.brain()
		br.set(memWalkTarget, walkTarget{target: newEntityTracker(p, false), speed: speed, closeEnough: 2})
		br.set(memLookTarget, newEntityTracker(p, true))
	}
	return &behavior{
		entry:       []memoryCondition{{memWalkTarget, memRegistered}, {memLookTarget, memRegistered}},
		noTimeout:   true,
		checkExtra:  valid,
		canStillUse: func(m *Mob, _ int64) bool { return valid(m) },
		start:       func(m *Mob, _ int64) { follow(m) },
		tick:        func(m *Mob, _ int64) { follow(m) },
		stop: func(m *Mob, _ int64) {
			m.brain().erase(memWalkTarget)
			m.brain().erase(memLookTarget)
		},
	}
}

func newShowTradesToPlayerAny(minDuration, maxDuration int) *behavior {
	return newShowTradesToPlayer(nil, minDuration, maxDuration)
}

// newShowTradesToPlayer ports ShowTradesToPlayer: a villager a player near
// looks at shows the trades for what the player holds, cycling through them.
func newShowTradesToPlayer(_ *villagerBehaviour, minDuration, maxDuration int) *behavior {
	var (
		playerItem   *item.Stack
		display      []item.Stack
		cycle, index int
		lookTime     int
	)
	valid := func(m *Mob) bool {
		target := m.brain().entity(m, memInteractionTarget)
		return target != nil && isPlayerEntity(target) && m.Alive() && entityAlive(target) && villagerOf(m).age >= 0 && m.DistanceToSqr(target) <= 17
	}
	lookAt := func(m *Mob) world.Entity {
		target := m.brain().entity(m, memInteractionTarget)
		m.brain().set(memLookTarget, newEntityTracker(target, true))
		return target
	}
	return &behavior{
		entry:       []memoryCondition{{memInteractionTarget, memPresent}},
		minDuration: minDuration, maxDuration: maxDuration,
		checkExtra: valid,
		canStillUse: func(m *Mob, _ int64) bool {
			return valid(m) && lookTime > 0 && m.brain().has(memInteractionTarget)
		},
		start: func(m *Mob, _ int64) {
			lookAt(m)
			cycle, index, lookTime = 0, 0, 40
		},
		tick: func(m *Mob, _ int64) {
			b := villagerOf(m)
			target := lookAt(m)
			held := item.Stack{}
			if h, ok := target.(interface {
				HeldItems() (item.Stack, item.Stack)
			}); ok {
				held, _ = h.HeldItems()
			}
			if playerItem == nil || !villagerSameItem(*playerItem, held) {
				playerItem = &held
				display = display[:0]
				if !held.Empty() {
					for _, o := range b.offers {
						if o.Uses < o.MaxUses && (villagerSameItem(held, o.Input) || villagerSameItem(held, o.SecondaryInput)) {
							display = append(display, o.Output)
						}
					}
					if len(display) > 0 {
						lookTime = 900
						b.setHeld(m, display[0])
					}
				}
			}
			if len(display) > 0 {
				if len(display) >= 2 {
					if cycle++; cycle >= 40 {
						cycle = 0
						if index++; index > len(display)-1 {
							index = 0
						}
						b.setHeld(m, display[index])
					}
				}
			} else {
				b.setHeld(m, item.Stack{})
				lookTime = min(lookTime, 40)
			}
			lookTime--
		},
		stop: func(m *Mob, _ int64) {
			m.brain().erase(memInteractionTarget)
			villagerOf(m).setHeld(m, item.Stack{})
			playerItem = nil
		},
	}
}

// villagerSameItem ports ItemStack.isSameItem.
func villagerSameItem(a, b item.Stack) bool {
	if a.Empty() || b.Empty() {
		return a.Empty() && b.Empty()
	}
	an, _ := a.Item().EncodeItem()
	bn, _ := b.Item().EncodeItem()
	return an == bn
}
