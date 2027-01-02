package entity

import (
	"slices"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

// villagerSecondaryPoiSensor ports SecondaryPoiSensor: the farmland around a
// farmer.
type villagerSecondaryPoiSensor struct{ b *villagerBehaviour }

func (villagerSecondaryPoiSensor) scanRate() int          { return 40 }
func (villagerSecondaryPoiSensor) requires() []memoryType { return []memoryType{memSecondaryJobSite} }
func (s villagerSecondaryPoiSensor) doTick(m *Mob, b *brain) {
	if s.b.profession != "minecraft:farmer" {
		b.erase(memSecondaryJobSite)
		return
	}
	// The stroll behaviour copies its chosen position, so the previous
	// scan's backing array belongs exclusively to this memory.
	previous, _ := b.get(memSecondaryJobSite)
	old, _ := previous.([]globalPos)
	sites := old[:0]
	dim, centre := m.tx.World().Dimension(), m.BlockPos()
	for x := -4; x <= 4; x++ {
		for y := -2; y <= 2; y++ {
			for z := -4; z <= 4; z++ {
				p := centre.Add(cube.Pos{x, y, z})
				if _, ok := m.tx.Block(p).(block.Farmland); ok {
					sites = append(sites, globalPos{dim: dim, pos: p})
				}
			}
		}
	}
	if len(sites) == 0 {
		b.erase(memSecondaryJobSite)
	} else if len(sites) != len(old) {
		b.set(memSecondaryJobSite, sites)
	}
}

// newStrollToPoiList ports StrollToPoiList: a villager near its job site
// strolls to one of the secondary POIs around it now and then.
func newStrollToPoiList(list memoryType, speed float64, closeEnough, maxDist int, near memoryType) *oneShot {
	var nextOK int64
	return newOneShot([]memoryCondition{{memWalkTarget, memRegistered}, {list, memPresent}, {near, memPresent}}, func(m *Mob, br *brain, time int64) bool {
		v, _ := br.get(list)
		sites := v.([]globalPos)
		if len(sites) == 0 {
			return false
		}
		target := sites[m.Random().NextInt(int32(len(sites)))]
		stay, _ := br.get(near)
		if target.dim != m.tx.World().Dimension() || stay.(globalPos).pos.Vec3Centre().Sub(m.data.Pos).LenSqr() >= float64(maxDist*maxDist) {
			return false
		}
		if time > nextOK {
			br.set(memWalkTarget, walkTarget{target: newBlockPosTracker(target.pos), speed: speed, closeEnough: closeEnough})
			nextOK = time + 100
		}
		return true
	})
}

// newHarvestFarmland ports HarvestFarmland: a farmer harvests the grown crops
// around it and plants seeds on the bare farmland, for up to ten seconds.
func newHarvestFarmland(b *villagerBehaviour) *behavior {
	var (
		target    *cube.Pos
		nextOK    int64
		worked    int
		farmlands []cube.Pos
	)
	pick := func(m *Mob) {
		target = nil
		if len(farmlands) > 0 {
			p := farmlands[m.Random().NextInt(int32(len(farmlands)))]
			target = &p
		}
	}
	valid := func(tx *world.Tx, pos cube.Pos) bool {
		if c, ok := tx.Block(pos).(block.Crop); ok && c.GrowthStage() >= 7 {
			return true
		}
		_, air := tx.Block(pos).(block.Air)
		_, farmland := tx.Block(pos.Side(cube.FaceDown)).(block.Farmland)
		return air && farmland
	}
	setTargets := func(m *Mob) {
		br := m.brain()
		br.set(memWalkTarget, walkTarget{target: newBlockPosTracker(*target), speed: villagerSpeed, closeEnough: 1})
		br.set(memLookTarget, newBlockPosTracker(*target))
	}
	return &behavior{
		entry: []memoryCondition{{memLookTarget, memAbsent}, {memWalkTarget, memAbsent}, {memSecondaryJobSite, memPresent}},
		checkExtra: func(m *Mob) bool {
			if mobGriefingDisabled(m.tx) || b.profession != "minecraft:farmer" {
				return false
			}
			farmlands = farmlands[:0]
			for x := -1; x <= 1; x++ {
				for y := -1; y <= 1; y++ {
					for z := -1; z <= 1; z++ {
						p := cube.PosFromVec3(m.data.Pos.Add(mgl64.Vec3{float64(x), float64(y), float64(z)}))
						if valid(m.tx, p) {
							farmlands = append(farmlands, p)
						}
					}
				}
			}
			pick(m)
			return target != nil
		},
		canStillUse: func(*Mob, int64) bool { return worked < 200 },
		start: func(m *Mob, time int64) {
			if time > nextOK && target != nil {
				setTargets(m)
			}
		},
		stop: func(m *Mob, time int64) {
			m.brain().erase(memLookTarget)
			m.brain().erase(memWalkTarget)
			worked = 0
			nextOK = time + 40
		},
		tick: func(m *Mob, time int64) {
			if target != nil && target.Vec3Centre().Sub(m.data.Pos).LenSqr() >= 1 {
				return
			}
			if target != nil && time > nextOK {
				pos := *target
				bl := m.tx.Block(pos)
				if c, ok := bl.(block.Crop); ok && c.GrowthStage() >= 7 {
					villagerBreakBlock(m, pos)
				}
				_, air := bl.(block.Air)
				_, farmland := m.tx.Block(pos.Side(cube.FaceDown)).(block.Farmland)
				if air && farmland {
					b.plantSeeds(m, pos)
				}
				if c, ok := bl.(block.Crop); ok && c.GrowthStage() < 7 {
					farmlands = slices.DeleteFunc(farmlands, func(p cube.Pos) bool { return p == pos })
					pick(m)
					if target != nil {
						nextOK = time + 20
						setTargets(m)
					}
				}
			}
			worked++
		},
	}
}

// villagerBreakBlock ports Level.destroyBlock with drops, for a villager.
func villagerBreakBlock(m *Mob, pos cube.Pos) {
	bl := m.tx.Block(pos)
	if breakable, ok := bl.(block.Breakable); ok {
		for _, drop := range breakable.BreakInfo().Drops(item.ToolNone{}, nil) {
			m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: pos.Vec3Centre()}, drop))
		}
	}
	m.tx.SetBlock(pos, nil, nil)
	m.tx.EmitGameEvent(world.GameEventBlockDestroy, pos.Vec3Centre(), world.GameEventContext{Source: m.Self, AffectedState: bl})
}

// plantSeeds plants the first plantable seed a farmer carries on bare
// farmland, as HarvestFarmland.tick does.
func (b *villagerBehaviour) plantSeeds(m *Mob, pos cube.Pos) {
	for i, s := range b.inventory.Slots() {
		if s.Empty() || !inItemTag(s, "villager_plantable_seeds") {
			continue
		}
		crop, ok := s.Item().(world.Block)
		if !ok {
			continue
		}
		m.tx.SetBlock(pos, crop, nil)
		m.tx.EmitGameEvent(world.GameEventBlockPlace, pos.Vec3Centre(), world.GameEventContext{Source: m.Self, AffectedState: crop})
		m.tx.PlaySound(pos.Vec3(), sound.ItemUseOn{Block: crop})
		_ = b.inventory.SetItem(i, s.Grow(-1))
		return
	}
}

// makeBread ports WorkAtComposter.makeBread: a farmer bakes up to three loaves
// out of its wheat while it carries no more than 36.
func (b *villagerBehaviour) makeBread(m *Mob) {
	if villagerItemCount(b.inventory.Slots(), "minecraft:bread") > 36 {
		return
	}
	loaves := min(3, villagerItemCount(b.inventory.Slots(), "minecraft:wheat")/3)
	if loaves == 0 {
		return
	}
	removeInventoryItems(b.inventory, "minecraft:wheat", loaves*3)
	if n, err := b.inventory.AddItem(item.NewStack(item.Bread{}, loaves)); err != nil && loaves-n > 0 {
		m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: m.data.Pos.Add(mgl64.Vec3{0, .5})}, item.NewStack(item.Bread{}, loaves-n)))
	}
}

func villagerItemCount(slots []item.Stack, name string) int {
	n := 0
	for _, s := range slots {
		if !s.Empty() {
			if sn, _ := s.Item().EncodeItem(); sn == name {
				n += s.Count()
			}
		}
	}
	return n
}

func removeInventoryItems(inv interface {
	Slots() []item.Stack
	SetItem(int, item.Stack) error
}, name string, count int) {
	for i, s := range inv.Slots() {
		if count <= 0 {
			return
		}
		if s.Empty() {
			continue
		}
		if sn, _ := s.Item().EncodeItem(); sn != name {
			continue
		}
		n := min(count, s.Count())
		_ = inv.SetItem(i, s.Grow(-n))
		count -= n
	}
}

func villagerWantsItem(stack item.Stack, profession string) bool {
	if villagerFoodPoints(stack) > 0 {
		return true
	}
	id, _ := stack.Item().EncodeItem()
	return profession == "minecraft:farmer" && (id == "minecraft:wheat_seeds" || id == "minecraft:beetroot_seeds" || id == "minecraft:bone_meal")
}
func villagerFoodPoints(stack item.Stack) int {
	id, _ := stack.Item().EncodeItem()
	switch id {
	case "minecraft:wheat", "minecraft:carrot", "minecraft:potato", "minecraft:beetroot":
		return 4 * stack.Count()
	case "minecraft:bread":
		return 12 * stack.Count()
	}
	return 0
}

// hasFoodPoints scans non-empty stacks under one inventory read lock.
// Stop at the first stack that brings the running total to the threshold.
func (b *villagerBehaviour) hasFoodPoints(needed int) bool {
	return needed <= 0 || b.inventory.ContainsItemFunc(1, func(stack item.Stack) bool {
		needed -= villagerFoodPoints(stack)
		return needed <= 0
	})
}

func (b *villagerBehaviour) hasItems(name string, count int) bool {
	return b.inventory.ContainsItemFunc(count, func(stack item.Stack) bool {
		id, _ := stack.Item().EncodeItem()
		return id == name
	})
}

func (v *Villager) HasExcessFood() bool { return v.behaviour().hasFoodPoints(24) }
func (v *Villager) WantsMoreFood() bool { return !v.behaviour().hasFoodPoints(12) }
func (v *Villager) EatAndDigestFood() {
	b := v.behaviour()
	if b.foodLevel < 12 {
		for slot, stack := range b.inventory.Slots() {
			if stack.Empty() {
				continue
			}
			pointsPerItem := villagerFoodPoints(item.NewStack(stack.Item(), 1))
			if pointsPerItem <= 0 {
				continue
			}
			for stack.Count() > 0 && b.foodLevel < 12 {
				stack = stack.Grow(-1)
				b.foodLevel += pointsPerItem
			}
			_ = b.inventory.SetItem(slot, stack)
			if b.foodLevel >= 12 {
				break
			}
		}
	}
	b.foodLevel = max(0, b.foodLevel-12)
}

func (v *Villager) FoodLevel() int { return v.behaviour().foodLevel }
func (v *Villager) AddFood(points int) {
	if points > 0 {
		v.behaviour().foodLevel = min(24, v.behaviour().foodLevel+points)
	}
}

// wantsToPickUp ports Villager.wantsToPickUp: food, the items villagers pick
// up and those its profession asks for, if there is room for them.
func (b *villagerBehaviour) wantsToPickUp(_ *Mob, s item.Stack) bool {
	name, _ := s.Item().EncodeItem()
	if !inItemTag(s, "villager_picks_up") && villagerFoodPoints(item.NewStack(s.Item(), 1)) == 0 && !slices.Contains(villagerRequestedItems(b.profession), name) {
		return false
	}
	for _, slot := range b.inventory.Slots() {
		if slot.Empty() || slot.Comparable(s) && slot.Count() < slot.MaxCount() {
			return true
		}
	}
	return false
}

// pickUpItems ports Mob.aiStep picking up loot for a villager, with
// InventoryCarrier.pickUpItem.
func (b *villagerBehaviour) pickUpItems(m *Mob) {
	if mobGriefingDisabled(m.tx) || !m.Alive() {
		return
	}
	box := m.BBox().GrowVec3(mgl64.Vec3{1, 0, 1})
	for e := range m.tx.EntitiesOfTypesWithin(box.Grow(1), itemEntityTypes) {
		stack, ok := pickableItem(e)
		if !ok || !e.H().Type().BBox(e).Translate(e.Position()).IntersectsWith(box) || !b.wantsToPickUp(m, stack) {
			continue
		}
		taken, _ := b.inventory.AddItem(stack)
		if taken <= 0 {
			continue
		}
		world.BroadcastEntityAction(m.tx, e, PickedUpAction{Collector: m.Self.(Collector)})
		takeItemEntity(m, e, taken)
	}
}

// newTradeWithVillager ports TradeWithVillager: villagers that meet gossip,
// and share their spare food, wheat and the items the other's profession
// wants.
func newTradeWithVillager() *behavior {
	var trades []string
	valid := func(m *Mob) bool { return villagerTargetValid(m, memInteractionTarget) != nil }
	return &behavior{
		entry:       []memoryCondition{{memInteractionTarget, memPresent}, {memNearestVisibleLivingEntities, memPresent}},
		checkExtra:  valid,
		canStillUse: func(m *Mob, _ int64) bool { return valid(m) },
		start: func(m *Mob, _ int64) {
			target := villagerTargetValid(m, memInteractionTarget)
			lockGazeAndWalkToEachOther(m, target, villagerSpeed, 2)
			trades = trades[:0]
			mine := villagerRequestedItems(villagerOf(m).profession)
			for _, it := range villagerRequestedItems(target.behaviour().profession) {
				if !slices.Contains(mine, it) {
					trades = append(trades, it)
				}
			}
		},
		tick: func(m *Mob, time int64) {
			target := villagerTargetValid(m, memInteractionTarget)
			if target == nil || m.DistanceToSqr(target) > 5 {
				return
			}
			lockGazeAndWalkToEachOther(m, target, villagerSpeed, 2)
			b := villagerOf(m)
			b.gossip(m, target, time)
			farmer := b.profession == "minecraft:farmer"
			if b.hasFoodPoints(24) && (farmer || target.WantsMoreFood()) {
				b.throwHalfStack(m, func(s item.Stack) bool { return villagerFoodPoints(item.NewStack(s.Item(), 1)) > 0 }, target)
			}
			if farmer && b.hasItems("minecraft:wheat", 33) {
				b.throwHalfStack(m, func(s item.Stack) bool { n, _ := s.Item().EncodeItem(); return n == "minecraft:wheat" }, target)
			}
			if len(trades) > 0 {
				b.throwHalfStack(m, func(s item.Stack) bool { n, _ := s.Item().EncodeItem(); return slices.Contains(trades, n) }, target)
			}
		},
		stop: func(m *Mob, _ int64) { m.brain().erase(memInteractionTarget) },
	}
}

// villagerRequestedItems ports VillagerProfession.requestedItems.
func villagerRequestedItems(profession string) []string {
	if profession == "minecraft:farmer" {
		return []string{"minecraft:wheat", "minecraft:wheat_seeds", "minecraft:beetroot_seeds", "minecraft:bone_meal"}
	}
	return nil
}

// throwHalfStack ports TradeWithVillager.throwHalfStack.
func (b *villagerBehaviour) throwHalfStack(m *Mob, match func(item.Stack) bool, target world.Entity) {
	for i, s := range b.inventory.Slots() {
		if s.Empty() || !match(s) {
			continue
		}
		var n int
		switch {
		case s.Count() > s.MaxCount()/2:
			n = s.Count() / 2
		case s.Count() > 24:
			n = s.Count() - 24
		default:
			continue
		}
		_ = b.inventory.SetItem(i, s.Grow(-n))
		throwVillagerItem(m, s.Grow(n-s.Count()), target.Position())
		return
	}
}

// Villagers throw gifts and shared food at the same speed along all axes.
func throwVillagerItem(m *Mob, stack item.Stack, target mgl64.Vec3) {
	const offset = float64(float32(.3))
	dir := target.Sub(m.data.Pos)
	if dir.LenSqr() > 0 {
		dir = dir.Normalize()
	}
	hand := mgl64.Vec3{m.data.Pos[0], m.EyeY() - offset, m.data.Pos[2]}
	m.tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: hand, Velocity: dir.Mul(offset)}, stack))
}
