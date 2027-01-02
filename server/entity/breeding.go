package entity

import (
	"github.com/dm-vev/adamant/server/internal/nbtconv"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/google/uuid"
)

const (
	// babyStartAge is AgeableMob.BABY_START_AGE: babies grow up after 20
	// minutes.
	babyStartAge = -24000
	// loveDuration is how long an animal stays in love after being fed.
	loveDuration = 600
)

// feedBreeder ports Animal.mobInteract and AgeableMob.mobInteract: food puts
// an adult that can fall in love in love when a player feeds it and lets a
// growing baby grow up a tenth of its remaining time faster, and a golden
// dandelion pauses or resumes the growth of a baby. The item is used up.
func feedBreeder(a breeder, user item.User, ctx *item.UseContext) bool {
	held, _ := user.HeldItems()
	if ctx == nil || held.Empty() {
		return false
	}
	b, age := a.breedingState(), a.ageTicks()
	if a.breedingFood(held) {
		player, isPlayer := user.(interface{ UUID() uuid.UUID })
		isPlayer = isPlayer && user.H() != nil && user.H().Type().EncodeEntity() == "minecraft:player"
		switch {
		case *age == 0 && b.inLove <= 0 && isPlayer && fallsInLove(a):
			ctx.SubtractFromCount(1)
			b.inLove, b.loveCause = loveDuration, player.UUID()
			viewBreederAction(a, LoveHeartsAction{})
			viewBreederState(a)
			return true
		case *age < 0 && !b.ageLocked:
			ctx.SubtractFromCount(1)
			ageUp(a, int(float32(-*age/20)*0.1), true)
			return true
		}
	}
	if itemNamed(held, "minecraft:golden_dandelion") && *age < 0 && b.ageLockTimer == 0 {
		// AgeableMob.setAgeLockedData: the baby starts growing anew.
		b.ageLocked, b.ageLockTimer = !b.ageLocked, 40
		setAge(a, babyStartAge)
		ctx.SubtractFromCount(1)
		a.currentTx().PlaySound(a.Position(), sound.MobGrowth{Paused: b.ageLocked})
		return true
	}
	return false
}

// fallsInLove ports Animal.canFallInLove beyond not being in love yet, which
// species like hoglins restrict further.
func fallsInLove(a breeder) bool {
	c, ok := a.(interface{ canFallInLove() bool })
	return !ok || c.canFallInLove()
}

// babyAt returns spawn options for a baby born at the breeder, facing south
// as Java snaps it to a zero rotation. Like EntityType.create for breeding,
// the baby skips the spawn initialisation of natural spawns.
func babyAt(a breeder) world.EntitySpawnOpts {
	return world.EntitySpawnOpts{Position: a.Position(), SpawnReason: "BREEDING", SpawnFinalized: true}
}

// animalNBT fills missing fields of the private extra-state copy from the
// flat save. An explicit zero or false in the extra state takes precedence.
func animalNBT(n map[string]any) map[string]any {
	state := readNativeMobExtraState(n)
	if state == nil {
		return n
	}
	for key, value := range n {
		if _, ok := state[key]; !ok {
			state[key] = value
		}
	}
	return state
}

// animalHealth reads the health attribute and falls back to flat tags for
// missing fields. Cats and parrots also write those tags on every save,
// so their Health and MaxHealth take precedence over the attribute.
func animalHealth(state map[string]any, preferTags bool) (health, maximum float64, set bool) {
	a, _ := nativeMobAttribute(state, "minecraft:health")
	health, maximum = a.Current, a.Base
	_, set = a.Raw["Current"]
	_, hasBase := a.Raw["Base"]
	if h, ok := state["Health"].(float32); ok && (preferTags || !set) {
		health, set = float64(h), true
	}
	if h, ok := state["MaxHealth"].(float32); ok && (preferTags || !hasBase) {
		maximum = float64(h)
	}
	if !isFiniteFloat(maximum) {
		maximum = 0
	}
	if !isFiniteFloat(health) {
		health, set = 0, false
	}
	return health, maximum, set
}

// encodeNBT adds the Java InLove, LoveCause, ForcedAge and AgeLocked tags.
func (b *breeding) encodeNBT(m map[string]any) map[string]any {
	m["InLove"], m["ForcedAge"], m["AgeLocked"] = int32(b.inLove), int32(b.forcedAge), boolByte(b.ageLocked)
	if b.loveCause != uuid.Nil {
		m["LoveCause"] = uuidIntArray(b.loveCause.String())
	}
	return m
}

// decodeNBT reads the Java InLove, LoveCause, ForcedAge and AgeLocked tags.
func (b *breeding) decodeNBT(m map[string]any) {
	b.inLove, b.forcedAge = int(nbtconv.Int32(m, "InLove")), int(nbtconv.Int32(m, "ForcedAge"))
	b.ageLocked = nbtBool(m, "AgeLocked")
	if id, err := uuid.Parse(uuidString(m["LoveCause"])); err == nil {
		b.loveCause = id
	}
}

// mixedDyeColour ports DyeColor.getMixedColor: the colour of the dye a
// crafting recipe of exactly two dyes of the colours passed makes, or either
// colour if no recipe does.
func mixedDyeColour(r *vanilla.Random, a, b item.Colour) item.Colour {
	for _, r := range recipe.Recipes() {
		s, ok := r.(recipe.Shapeless)
		if !ok || s.Block() != "crafting_table" || len(s.Input()) != 2 || len(s.Output()) != 1 {
			continue
		}
		out, ok := s.Output()[0].Item().(item.Dye)
		if !ok {
			continue
		}
		c0, ok0 := recipeDyeColour(s.Input()[0])
		c1, ok1 := recipeDyeColour(s.Input()[1])
		if ok0 && ok1 && (c0 == a && c1 == b || c0 == b && c1 == a) {
			return out.Colour
		}
	}
	return randomParent(r, a, b)
}

// recipeDyeColour returns the colour of a recipe ingredient that is a dye.
func recipeDyeColour(i recipe.Item) (item.Colour, bool) {
	s, ok := i.(item.Stack)
	if !ok {
		return item.Colour{}, false
	}
	d, ok := s.Item().(item.Dye)
	return d.Colour, ok
}

// blockItemInTag reports whether the stack holds the item of a block in the
// vanilla block tag, as item tags copied from block tags hold.
func blockItemInTag(stack item.Stack, tag string) bool {
	b, ok := stack.Item().(world.Block)
	return ok && !stack.Empty() && blockInTag(b, tag)
}
