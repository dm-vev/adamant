package entity

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/loot"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type horse struct{ *Mount }
type donkey struct{ *Mount }
type mule struct{ *Mount }
type skeletonHorse struct{ *Mount }
type zombieHorse struct{ *Mount }

var (
	horseType = equineSpecies(mountType{
		native: "horse", height: 1.6, health: 53, speed: .225, jump: .7,
		wrap: func(m *Mount) world.Entity { return &horse{m} },
	})
	donkeyType = equineSpecies(mountType{
		native: "donkey", height: 1.5, health: 53, speed: .175, jump: .5, canChest: true,
		wrap: func(m *Mount) world.Entity { return &donkey{m} },
	})
	muleType = equineSpecies(mountType{
		native: "mule", height: 1.6, health: 53, speed: .175, jump: .5, canChest: true,
		wrap: func(m *Mount) world.Entity { return &mule{m} },
	})
	skeletonHorseType = equineSpecies(mountType{
		native: "skeleton_horse", height: 1.6, health: 15, speed: .2, jump: .7,
		wrap: func(m *Mount) world.Entity { return &skeletonHorse{m} },
	})
	zombieHorseType = equineSpecies(mountType{
		native: "zombie_horse", height: 1.6, health: 25, speed: .225, jump: .7, mobSteered: true,
		wrap: func(m *Mount) world.Entity { return &zombieHorse{m} },
	})
)

func equineSpecies(t mountType) *mountType {
	t.width, t.stepHeight, t.maxTemper = 1.3965, 1, 100
	t.rears, t.grazes, t.canSaddle = true, true, true
	t.newBehaviour = newEquineBehaviour
	if t.canChest {
		t.babyScale, t.containerSize = .5, 16
	} else {
		t.babyScale, t.containerSize = .7, 2
	}
	return &t
}

func NewHorse(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountHorse).spawn(o)
}

func NewDonkey(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountDonkey).spawn(o)
}

func NewMule(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountMule).spawn(o)
}

func NewSkeletonHorse(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountSkeletonHorse).spawn(o)
}

func NewSkeletonHorseTrap(o world.EntitySpawnOpts) *world.EntityHandle {
	c := defaultMountConfig(mountSkeletonHorse)
	c.SkeletonTrap = true
	return c.spawn(o)
}

func NewZombieHorse(o world.EntitySpawnOpts) *world.EntityHandle {
	return defaultMountConfig(mountZombieHorse).spawn(o)
}

type equineBehaviour struct {
	mountBase
	seats    [1]*world.EntityHandle
	armor    item.Stack
	trap     bool
	trapTime int32
}

func newEquineBehaviour(t *mountType, c mountConfig) mountData {
	b := &equineBehaviour{trap: c.SkeletonTrap}
	b.init(t, c, b.seats[:], &b.armor)
	return b
}

func (b *equineBehaviour) readMountState(state map[string]any) {
	b.trap = nbtconv.Bool(state, "SkeletonTrap")
	b.trapTime = nbtconv.Int32(state, "SkeletonTrapTime")
}

func (b *equineBehaviour) writeMountState(state map[string]any) {
	state["SkeletonTrap"], state["SkeletonTrapTime"] = b.trap, b.trapTime
}

func (b *equineBehaviour) tickMount(m *Mount, tx *world.Tx) bool {
	e := m.Ent
	b.effects.Tick(m, tx)
	if b.species == zombieHorseType && sunBurnTick(e, tx) && b.armor.Empty() {
		// Mob.burnUndead: the armour a zombie horse wears on its body,
		// ZombieHorse.sunProtectionSlot, shades it.
		if e.OnFireDuration() < 8*time.Second {
			e.SetOnFire(8 * time.Second)
		}
	}
	if b.species == skeletonHorseType && b.trap {
		// SkeletonHorse.aiStep: an unsprung trap leaves after 15 minutes.
		if b.trapTime >= 18000 {
			_ = e.CloseIn(tx)
			return false
		}
		b.trapTime++
	}

	return true
}

func (*equineBehaviour) passengerOffset(int) mgl64.Vec3 { return mgl64.Vec3{0, 1.35, 0} }
func (b *equineBehaviour) riderPosition(world.Entity) mgl64.Vec3 {
	pos := mgl64.Vec3{0, 1.1, -.2}
	switch b.species {
	case donkeyType:
		pos[1] = .925
	case muleType:
		pos[1] = .975
	}
	return pos
}

func (b *equineBehaviour) interactMount(m *Mount, tx *world.Tx, user item.User, ctx *item.UseContext, held item.Stack, sneaking bool) bool {
	if b.species == skeletonHorseType {
		// SkeletonHorse.mobInteract: untamed skeleton horses ignore players.
		return b.tamed && m.interactAbstractHorse(tx, user, ctx, held, sneaking)
	}
	return m.interactHorse(tx, user, ctx, held, sneaking)
}

func (b *equineBehaviour) wearable(s item.Stack) bool {
	return (b.species == horseType || b.species == zombieHorseType) && mountArmor(s)
}

func mountArmor(s item.Stack) bool {
	if s.Empty() {
		return false
	}
	switch s.Item().(type) {
	case item.LeatherHorseArmour, item.CopperHorseArmour, item.IronHorseArmour, item.GoldenHorseArmour, item.DiamondHorseArmour, item.NetheriteHorseArmour:
		return true
	default:
		return false
	}
}

func (b *equineBehaviour) breedingFood(stack item.Stack) bool {
	if b.species == zombieHorseType {
		return itemNamed(stack, "minecraft:red_mushroom")
	}
	return itemNamed(stack, "minecraft:wheat", "minecraft:sugar", "minecraft:hay_block", "minecraft:apple", "minecraft:carrot", "minecraft:golden_carrot", "minecraft:golden_apple", "minecraft:enchanted_golden_apple")
}

func (b *equineBehaviour) handleEating(m *Mount, user item.User, stack item.Stack) bool {
	name, _ := stack.Item().EncodeItem()
	heal, grow, temper, love := 0.0, 0, 0, false
	switch name {
	case "minecraft:wheat":
		heal, grow, temper = 2, 20, 3
	case "minecraft:sugar":
		heal, grow, temper = 1, 30, 3
	case "minecraft:hay_block":
		heal, grow = 20, 180
	case "minecraft:apple":
		heal, grow, temper = 3, 60, 3
	case "minecraft:red_mushroom":
		heal, temper = 3, 3
	case "minecraft:carrot":
		heal, grow, temper = 3, 60, 3
	case "minecraft:golden_carrot":
		heal, grow, temper, love = 4, 60, 5, true
	case "minecraft:golden_apple", "minecraft:enchanted_golden_apple":
		heal, grow, temper, love = 10, 240, 10, true
	}

	return b.feed(m, user, heal, grow, temper, love)
}

func (b *equineBehaviour) canMate(other *Mount) bool {
	s := other.b().species
	return (b.species == horseType || b.species == donkeyType) && (s == horseType || s == donkeyType)
}

func (b *equineBehaviour) offspring(m, other *Mount, r *vanilla.Random) mountConfig {
	kind := mountMule
	if b.species == other.b().species {
		if b.species == horseType {
			kind = mountHorse
		} else {
			kind = mountDonkey
		}
	}
	c := inheritedMountConfig(kind, m, other, r)
	if kind == mountHorse {
		c.Variant = horseOffspringLook(r, b.variant, other.b().variant)
	}
	return c
}

// horseOffspringLook ports the colour and markings choice of
// Horse.getBreedOffspring: four in nine foals take the colour of the parent
// that bred, four of the partner and one a random one, and two in five the
// markings of either parent or one in five random markings.
func horseOffspringLook(r *vanilla.Random, own, partner int) int {
	colour := own & 0xff
	switch roll := randInt(r, 9); {
	case roll >= 8:
		colour = randInt(r, 7)
	case roll >= 4:
		colour = partner & 0xff
	}
	markings := own >> 8 & 0xff
	switch roll := randInt(r, 5); {
	case roll >= 4:
		markings = randInt(r, 5)
	case roll >= 2:
		markings = partner >> 8 & 0xff
	}
	return colour | markings<<8
}

// MarkVariant returns the markings of a horse by Bedrock's number, which the
// world format saves in the second byte of the variant and Bedrock clients
// are sent.
func (m *Mount) MarkVariant() int32 {
	if m.b().species != horseType {
		return 0
	}
	return int32(m.b().variant >> 8 & 0xff)
}

func (b *equineBehaviour) finalizeMount(m *Mount, reason string, random *vanilla.Random, data *mountSpawnGroup, grouped bool) (float32, bool) {
	if b.species == zombieHorseType && reason == "natural" && m.tx != nil {
		// ZombieHorse.finalizeSpawn: zombie horses spawn ridden by a zombie
		// with an iron spear.
		opts := world.EntitySpawnOpts{Position: m.Position(), Rotation: cube.Rotation{m.Rotation().Yaw(), 0}, SpawnReason: reason}
		if zomb, ok := m.tx.AddEntity(NewZombie(opts)).(*zombie); ok {
			zomb.state().main = item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1)
			m.addMobPassenger(m.tx, zomb, false)
		}
	}
	switch b.species {
	case horseType:
		// Horse.finalizeSpawn: horses of a group share their colour.
		colour := 0
		if grouped {
			colour = data.variant
		} else {
			colour = int(random.NextInt(7))
		}
		b.variant = colour | int(random.NextInt(5))<<8
		data.variant = colour
		b.health.SetMaxHealth(horseMaxHealth(random))
		b.movementSpeed = (.45 + random.NextDouble()*.3 + random.NextDouble()*.3 + random.NextDouble()*.3) * .25
		b.jumpStrength = horseJumpStrength(random)
	case donkeyType, muleType:
		b.health.SetMaxHealth(horseMaxHealth(random))
	case skeletonHorseType:
		b.jumpStrength = horseJumpStrength(random)
	case zombieHorseType:
		b.jumpStrength = .5 + (random.NextDouble()+random.NextDouble()+random.NextDouble())/15
		b.movementSpeed = (9 + random.NextDouble() + random.NextDouble() + random.NextDouble()) / float64(float32(42.16))
	}

	return .2, true
}

// horseJumpStrength ports AbstractHorse.generateJumpStrength.
func horseJumpStrength(random *vanilla.Random) float64 {
	return float64(float32(.4)) + random.NextDouble()*.2 + random.NextDouble()*.2 + random.NextDouble()*.2
}

func (m *Mount) Trap() bool {
	b, ok := m.Behaviour().(*equineBehaviour)
	return ok && b.trap
}

func (m *Mount) SetTrap(v bool) {
	if b, ok := m.Behaviour().(*equineBehaviour); ok && b.species == skeletonHorseType {
		b.trap = v
		if v {
			b.trapTime = 0
		}
	}
}

// skeletonTrapGoal ports SkeletonTrapGoal: a skeleton trap horse springs
// once a living player comes within ten blocks.
type skeletonTrapGoal struct {
	goalFlags
	mount *equineBehaviour
}

func (g *skeletonTrapGoal) CanUse(m *Mob) bool {
	return g.mount.trap && nearbyAlivePlayer(m.tx, m.data.Pos, 10)
}

func (g *skeletonTrapGoal) Tick(m *Mob) { g.mount.springSkeletonTrap(m) }

// nearbyAlivePlayer ports Level.hasNearbyAlivePlayer.
func nearbyAlivePlayer(tx *world.Tx, pos mgl64.Vec3, dist float64) bool {
	for p := range tx.Players() {
		if !spectator(p) && entityAlive(p) && p.Position().Sub(pos).LenSqr() < dist*dist {
			return true
		}
	}
	return false
}

// springSkeletonTrap ports SkeletonTrapGoal.tick: the horse is tamed and,
// under a lightning bolt that only flashes, it and three more skeleton
// horses spawn ridden by armoured skeletons with enchanted gear.
func (b *equineBehaviour) springSkeletonTrap(m *Mob) {
	tx := m.tx
	difficulty := tx.LocalDifficulty(m.BlockPos())
	b.trap, b.tamed, b.ageTicks = false, true, 0
	pos := m.data.Pos
	tx.AddEntity(NewVisualLightning(world.EntitySpawnOpts{Position: tx.RedirectLightning(pos)}))
	skeleton := trapSkeleton(tx, difficulty, pos)
	if skeleton == nil {
		return
	}
	mobStartRiding(tx, skeleton, m.Self, true)
	r := m.Random()
	for range 3 {
		horse, ok := tx.AddEntity(NewSkeletonHorse(world.EntitySpawnOpts{Position: pos, SpawnReason: "triggered"})).(*skeletonHorse)
		if !ok {
			continue
		}
		horse.b().tamed, horse.b().ageTicks = true, 0
		horse.SetPersistenceRequired(true)
		if ai, _ := horse.Ent.mobAI(); ai != nil {
			ai.setInvulnerableTime(tx, 60)
		}
		rider := trapSkeleton(tx, difficulty, pos)
		if rider == nil {
			continue
		}
		mobStartRiding(tx, rider, horse, true)
		// RandomSource.triangle(0, 1.1485) on both axes.
		horse.SetVelocity(horse.Velocity().Add(mgl64.Vec3{1.1485 * (r.NextDouble() - r.NextDouble()), 0, 1.1485 * (r.NextDouble() - r.NextDouble())}))
	}
}

// trapSkeleton ports SkeletonTrapGoal.createSkeleton: a skeleton in an iron
// helmet unless it wears another, whose weapon and helmet are enchanted as
// mob spawn equipment.
func trapSkeleton(tx *world.Tx, difficulty world.LocalDifficulty, pos mgl64.Vec3) *skeleton {
	skel, ok := tx.AddEntity(NewSkeleton(world.EntitySpawnOpts{Position: pos, SpawnReason: "triggered"})).(*skeleton)
	if !ok {
		return nil
	}
	skel.SetPersistenceRequired(true)
	if ai, _ := skel.Ent.mobAI(); ai != nil {
		ai.setInvulnerableTime(tx, 60)
	}
	s := skel.state()
	if s.head.Empty() {
		s.head = item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1)
	}
	m, _ := mobOf(skel)
	enchant := func(stack item.Stack) item.Stack {
		if stack.Empty() || m == nil {
			return stack
		}
		var types []item.EnchantmentType
		for _, e := range stack.Enchantments() {
			types = append(types, e.Type())
		}
		enchanted, err := loot.EnchantMobSpawnEquipment(stack.WithoutEnchantments(types...), difficulty.SpecialMultiplier(), m.Random())
		if err != nil {
			return stack
		}
		return enchanted
	}
	s.main, s.head = enchant(s.main), enchant(s.head)
	viewers := tx.Viewers(pos)
	var itemsB, armourB world.Broadcast
	for _, v := range viewers {
		if bv, ok := v.(world.EntityBroadcastViewer); ok {
			bv.ViewEntityItemsShared(skel, &itemsB)
			bv.ViewEntityArmourShared(skel, &armourB)
		} else {
			v.ViewEntityItems(skel)
			v.ViewEntityArmour(skel)
		}
	}
	tx.ReleaseViewers(viewers)
	return skel
}
