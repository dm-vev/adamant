package player

import (
	"math"
	"math/rand/v2"
	"time"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world/sound"
)

// Experience returns the amount of experience the player has.
func (p *Player) Experience() int {
	return p.experience.Experience()
}

// EnchantmentSeed is a seed used to calculate random enchantments with enchantment tables.
func (p *Player) EnchantmentSeed() int64 {
	return p.enchantSeed
}

// ResetEnchantmentSeed resets the enchantment seed to a new random value.
func (p *Player) ResetEnchantmentSeed() {
	p.enchantSeed = rand.Int64()
}

// AddExperience adds experience to the player.
func (p *Player) AddExperience(amount int) int {
	if !p.dispatchExperienceGainEvent(&amount) {
		return 0
	}
	before := p.experience.Level()
	level, _ := p.experience.Add(amount)
	if level/5 > before/5 {
		p.PlaySound(sound.LevelUp{})
	} else if amount > 0 {
		p.PlaySound(sound.Experience{})
	}
	p.client().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
	return amount
}

// RemoveExperience removes experience from the player.
func (p *Player) RemoveExperience(amount int) {
	p.experience.Add(-amount)
	p.client().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
}

// ExperienceLevel returns the experience level of the player.
func (p *Player) ExperienceLevel() int {
	return p.experience.Level()
}

// SetExperienceLevel sets the experience level of the player. The level must have a value between 0 and 2,147,483,647,
// otherwise the method panics.
func (p *Player) SetExperienceLevel(level int) {
	p.experience.SetLevel(level)
	p.client().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
}

// ExperienceProgress returns the experience progress of the player.
func (p *Player) ExperienceProgress() float64 {
	return p.experience.Progress()
}

// SetExperienceProgress sets the experience progress of the player. The progress must have a value between 0.0 and 1.0, otherwise
// the method panics.
func (p *Player) SetExperienceProgress(progress float64) {
	p.experience.SetProgress(progress)
	p.client().SendExperience(p.ExperienceLevel(), p.ExperienceProgress())
}

// CanCollectExperience checks if the player can collect experience, which is true if the player is not dead,
// is in a game mode that allows interaction and if 100ms have passed since the last experience collection.
func (p *Player) CanCollectExperience() bool {
	if p.Dead() || !p.GameMode().AllowsInteraction() {
		return false
	}
	if last := p.lastXPPickup; last != nil && time.Since(*last) < time.Millisecond*100 {
		return false
	}
	return true
}

// CollectExperience makes the player collect the experience points passed, adding it to the experience manager. A bool
// is returned indicating whether the player was able to collect the experience or not, due to the 100ms delay between
// experience collection or if the player was dead or in a game mode that doesn't allow collection.
func (p *Player) CollectExperience(value int) bool {
	if !p.CanCollectExperience() {
		return false
	}
	remaining, repaired := p.mendItemsChecked(value)
	now := time.Now()
	p.lastXPPickup = &now
	if remaining > 0 {
		if p.AddExperience(remaining) > 0 {
			return true
		}
		if repaired {
			// Mending already consumed part of the orb, so consume the orb to
			// prevent an infinite mending loop when AddExperience returns 0.
			p.PlaySound(sound.Experience{})
			return true
		}
		return false
	}

	p.PlaySound(sound.Experience{})
	return true
}

// mendItems handles the mending enchantment when collecting experience, it then returns the leftover experience.
func (p *Player) mendItems(xp int) int {
	remaining, _ := p.mendItemsChecked(xp)
	return remaining
}

func (p *Player) mendItemsChecked(xp int) (int, bool) {
	if xp <= 0 {
		return xp, false
	}
	type candidate struct {
		stack      item.Stack
		armourSlot int // -1 for offHand, -2 for held, >= 0 for armour slot
	}
	candidates := make([]candidate, 0, 6)
	held, offHand := p.HeldItems()
	if _, ok := offHand.Enchantment(enchantment.Mending); ok && offHand.Durability() < offHand.MaxDurability() {
		candidates = append(candidates, candidate{stack: offHand, armourSlot: -1})
	}
	if _, ok := held.Enchantment(enchantment.Mending); ok && held.Durability() < held.MaxDurability() {
		candidates = append(candidates, candidate{stack: held, armourSlot: -2})
	}
	armourInv := p.Armour().Inventory()
	for slot := range armourInv.Size() {
		i, err := armourInv.Item(slot)
		if err != nil || i.Empty() || i.Durability() == i.MaxDurability() {
			continue
		}
		if _, ok := i.Enchantment(enchantment.Mending); ok {
			candidates = append(candidates, candidate{stack: i, armourSlot: slot})
		}
	}
	if len(candidates) == 0 {
		return xp, false
	}
	chosen := candidates[rand.IntN(len(candidates))]
	repairAmount := math.Min(float64(chosen.stack.MaxDurability()-chosen.stack.Durability()), float64(xp*2))
	repairedItem := chosen.stack.WithDurability(chosen.stack.Durability() + int(repairAmount))
	if repairAmount >= 2 {
		// mending removes 1 experience point for every 2 durability points. If the repaired durability is less than 2,
		// then no experience is removed.
		xp -= int(math.Ceil(repairAmount / 2))
	}
	switch chosen.armourSlot {
	case -1:
		p.SetHeldItems(held, repairedItem)
	case -2:
		p.SetHeldItems(repairedItem, offHand)
	default:
		_ = armourInv.SetItem(chosen.armourSlot, repairedItem)
	}
	return xp, repairAmount > 0
}
