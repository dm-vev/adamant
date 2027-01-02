package block

import (
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

const maxBeehiveOccupants = 3

var (
	hashBeehive = NextHash()
	hashBeeNest = NextHash()
)

// Beehive is a crafted hive. Occupants use the native Bedrock block-actor
// schema and preserve each bee's actor payload while it is inside the hive.
type Beehive struct {
	solid
	Facing     cube.Direction
	HoneyLevel int
	Occupants  []any
	FlowerPos  map[string]any
}

// BeeNest is the naturally generated counterpart of Beehive.
type BeeNest struct{ Beehive }

// ComparatorOutput is the native honey_level block state for both hive types.
func (h Beehive) ComparatorOutput(*world.Tx, cube.Pos) uint8 {
	return uint8(min(max(h.HoneyLevel, 0), 5))
}

func (h Beehive) Model() world.BlockModel     { return model.Solid{} }
func (h Beehive) EncodeItem() (string, int16) { return "minecraft:beehive", 0 }
func (h Beehive) EncodeBlock() (string, map[string]any) {
	return "minecraft:beehive", map[string]any{"direction": int32(horizontalDirection(h.Facing)), "honey_level": int32(h.HoneyLevel)}
}

func (h Beehive) Hash() (uint64, uint64) {
	return hashBeehive, uint64(h.Facing) | uint64(h.HoneyLevel)<<2
}

func (h BeeNest) EncodeItem() (string, int16) { return "minecraft:bee_nest", 0 }
func (h BeeNest) EncodeBlock() (string, map[string]any) {
	return "minecraft:bee_nest", map[string]any{"direction": int32(horizontalDirection(h.Facing)), "honey_level": int32(h.HoneyLevel)}
}

func (h BeeNest) Hash() (uint64, uint64) {
	return hashBeeNest, uint64(h.Facing) | uint64(h.HoneyLevel)<<2
}

func allBeehives() []world.Block {
	blocks := make([]world.Block, 0, 48)
	for _, face := range []cube.Direction{cube.North, cube.East, cube.South, cube.West} {
		for honey := range 6 {
			blocks = append(blocks, Beehive{Facing: face, HoneyLevel: honey}, BeeNest{Beehive: Beehive{Facing: face, HoneyLevel: honey}})
		}
	}
	return blocks
}

// BreakInfo ports the loot of a beehive: it keeps its bees and honey only
// when mined with silk touch.
func (h Beehive) BreakInfo() BreakInfo {
	return newBreakInfo(0.6, alwaysHarvestable, axeEffective, func(_ item.Tool, enchantments []item.Enchantment) []item.Stack {
		if hasSilkTouch(enchantments) {
			return []item.Stack{item.NewStack(h.withContents(), 1)}
		}
		return []item.Stack{item.NewStack(Beehive{}, 1)}
	}).withBreakHandler(func(pos cube.Pos, tx *world.Tx, u item.User) { breakBeehive(pos, h.Occupants, tx, u) })
}

// withContents returns the hive as an item keeping its bees and honey.
func (h Beehive) withContents() Beehive {
	return Beehive{HoneyLevel: h.HoneyLevel, Occupants: cloneHiveOccupants(h.Occupants)}
}

// UseOnBlock places the hive facing the placer with a deep copy of its stored
// occupants and flower position so repeated placements never share state.
func (h Beehive) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, h)
	if !used {
		return false
	}
	h.Facing = user.Rotation().Direction().Opposite()
	h.Occupants = cloneHiveOccupants(h.Occupants)
	h.FlowerPos = cloneHiveMap(h.FlowerPos)
	place(tx, pos, h, user, ctx)
	return placed(ctx)
}

// UseOnBlock places the bee nest facing the placer with a deep copy of its
// stored occupants and flower position.
func (h BeeNest) UseOnBlock(pos cube.Pos, face cube.Face, _ mgl64.Vec3, tx *world.Tx, user item.User, ctx *item.UseContext) bool {
	pos, _, used := firstReplaceable(tx, pos, face, h)
	if !used {
		return false
	}
	h.Facing = user.Rotation().Direction().Opposite()
	h.Occupants = cloneHiveOccupants(h.Occupants)
	h.FlowerPos = cloneHiveMap(h.FlowerPos)
	place(tx, pos, h, user, ctx)
	return placed(ctx)
}

// CreativeDrops ports BeehiveBlock.playerWillDestroy: a hive with bees or
// honey a creative player breaks drops with them.
func (h Beehive) CreativeDrops() []item.Stack {
	if len(h.Occupants) == 0 && h.HoneyLevel == 0 {
		return nil
	}
	return []item.Stack{item.NewStack(h.withContents(), 1)}
}

// breakBeehive ports BeehiveBlock.playerDestroy: the bees of a hive broken
// without silk touch burst out at the player, and the bees around attack. A
// creative player keeps them in the hive it drops.
func breakBeehive(pos cube.Pos, occupants []any, tx *world.Tx, u item.User) {
	if u != nil {
		if mode, ok := u.(interface{ GameMode() world.GameMode }); ok && mode.GameMode().CreativeInventory() {
			return
		}
		if held, _ := u.HeldItems(); hasSilkTouch(held.Enchantments()) {
			return
		}
	}
	emergencyReleaseHiveOccupants(pos, occupants, tx, u, false)
	angerNearbyBees(pos, tx)
}

// BreakInfo ports the loot of a bee nest: it drops only to silk touch,
// keeping its bees and honey.
func (h BeeNest) BreakInfo() BreakInfo {
	return newBreakInfo(0.6, alwaysHarvestable, axeEffective, func(_ item.Tool, enchantments []item.Enchantment) []item.Stack {
		if hasSilkTouch(enchantments) {
			return []item.Stack{item.NewStack(BeeNest{h.withContents()}, 1)}
		}
		return nil
	}).withBreakHandler(func(pos cube.Pos, tx *world.Tx, u item.User) {
		breakBeehive(pos, h.Occupants, tx, u)
	})
}

// CreativeDrops ...
func (h BeeNest) CreativeDrops() []item.Stack {
	if len(h.Occupants) == 0 && h.HoneyLevel == 0 {
		return nil
	}
	return []item.Stack{item.NewStack(BeeNest{h.withContents()}, 1)}
}

func (h Beehive) ShearDrops() item.Stack {
	if h.HoneyLevel != 5 {
		return item.Stack{}
	}
	return item.NewStack(item.Honeycomb{}, 3)
}

func (h BeeNest) ShearDrops() item.Stack { return h.Beehive.ShearDrops() }

// HoneyHarvested ports what BeehiveBlock.useItemOn does once shears or a
// glass bottle took the honey of a hive: unless smoke from a campfire below
// calms them, the bees around attack and those inside burst out at the
// player.
func (h Beehive) HoneyHarvested(pos cube.Pos, tx *world.Tx, user item.User) {
	if campfireSmokes(pos, tx) {
		return
	}
	current := tx.Block(pos)
	occupants := hiveOccupants(current)
	if len(occupants) > 0 {
		angerNearbyBees(pos, tx)
	}
	remaining := emergencyReleaseHiveOccupants(pos, occupants, tx, user, false)
	switch c := current.(type) {
	case Beehive:
		c.Occupants = remaining
		tx.SetBlock(pos, c, nil)
	case BeeNest:
		c.Occupants = remaining
		tx.SetBlock(pos, c, nil)
	}
}

// HoneyHarvested ...
func (h BeeNest) HoneyHarvested(pos cube.Pos, tx *world.Tx, user item.User) {
	h.Beehive.HoneyHarvested(pos, tx, user)
}

// hiveOccupants returns the bees inside a hive block.
func hiveOccupants(b world.Block) []any {
	switch h := b.(type) {
	case Beehive:
		return h.Occupants
	case BeeNest:
		return h.Occupants
	}
	return nil
}

// BeesStayInHive ports the bees_stay_in_hive environment attribute: bees stay
// in their hives at night in the Overworld and while it rains.
func BeesStayInHive(tx *world.Tx) bool {
	if tx.Raining() {
		return true
	}
	t := tx.World().Time() % 24000
	return tx.World().Dimension() == world.Overworld && t >= 12542 && t < 23460
}

// hiveBee is a bee a hive releases or angers.
type hiveBee interface {
	world.Entity
	Target() world.Entity
	SetTarget(target world.Entity)
	SetStayOutOfHive(ticks int)
}

// angerNearbyBees ports BeehiveBlock.angerNearbyBees: every bee near the
// hive without a target attacks a random player near it.
func angerNearbyBees(pos cube.Pos, tx *world.Tx) {
	box := cube.Box(float64(pos[0])-8, float64(pos[1])-6, float64(pos[2])-8, float64(pos[0])+9, float64(pos[1])+7, float64(pos[2])+9)
	var bees []hiveBee
	var players []world.Entity
	for e := range tx.EntitiesWithin(box) {
		switch e.H().Type().EncodeEntity() {
		case "minecraft:bee":
			if b, ok := e.(hiveBee); ok {
				bees = append(bees, b)
			}
		case "minecraft:player":
			players = append(players, e)
		}
	}
	if len(bees) == 0 || len(players) == 0 {
		return
	}
	for _, b := range bees {
		if b.Target() == nil {
			b.SetTarget(players[tx.RegionRandom().NextInt(int32(len(players)))])
		}
	}
}

// campfireSmokes ports CampfireBlock.isSmokeyPos: a lit campfire up to five
// blocks below, with nothing in the way of its smoke.
func campfireSmokes(pos cube.Pos, tx *world.Tx) bool {
	lit := func(p cube.Pos) bool {
		c, ok := tx.Block(p).(Campfire)
		return ok && !c.Extinguished
	}
	post := cube.Box(6.0/16, 0, 6.0/16, 10.0/16, 1, 10.0/16)
	for i := 1; i <= 5; i++ {
		check := pos.Sub(cube.Pos{0, i, 0})
		if lit(check) {
			return true
		}
		// Java tests the shape of the block below in the context of the
		// hive itself.
		for _, box := range tx.Block(check).Model().BBox(pos, tx) {
			if box.IntersectsWith(post) {
				return lit(check.Side(cube.FaceDown))
			}
		}
	}
	return false
}

func (h Beehive) FillBottle() (world.Block, item.Stack, bool) {
	if h.HoneyLevel < 5 {
		return h, item.Stack{}, false
	}
	// BeehiveBlock.resetHoneyLevel.
	h.HoneyLevel = 0
	return h, item.NewStack(item.HoneyBottle{}, 1), true
}

func (h BeeNest) FillBottle() (world.Block, item.Stack, bool) {
	b, s, ok := h.Beehive.FillBottle()
	if !ok {
		return h, s, false
	}
	return BeeNest{Beehive: b.(Beehive)}, s, true
}

func (h Beehive) Carve(cube.Face) (world.Block, bool) {
	if h.HoneyLevel < 5 {
		return h, false
	}
	h.HoneyLevel = 0
	return h, true
}

func (h BeeNest) Carve(f cube.Face) (world.Block, bool) {
	b, ok := h.Beehive.Carve(f)
	if !ok {
		return h, false
	}
	return BeeNest{Beehive: b.(Beehive)}, true
}

var _ world.Block = Beehive{}
var _ world.Block = BeeNest{}
var _ interface{ EncodeNBT() map[string]any } = Beehive{}
var _ interface {
	FillBottle() (world.Block, item.Stack, bool)
} = Beehive{}
var _ interface {
	Carve(cube.Face) (world.Block, bool)
} = Beehive{}
var _ interface {
	EmergencyRelease(cube.Pos, *world.Tx)
} = Beehive{}
var _ interface {
	EmergencyRelease(cube.Pos, *world.Tx)
} = BeeNest{}
