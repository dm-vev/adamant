package player

import (
	"errors"
	"fmt"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
)

// Java's interaction ranges, which Menu adds its buffer to: blocks, and
// entities, in survival and in game modes with the creative inventory.
const (
	menuBlockRange, menuCreativeBlockRange   = 4.5, 5.0
	menuEntityRange, menuCreativeEntityRange = 3.0, 5.0
)

// errMenuFlood is what the operations of a batch beyond the operations a
// player may make in a tick fail with.
var errMenuFlood = errors.New("anti-cheat: more menu operations in a tick than Menu allows")

// menuState is what Menu keeps of the batches of a client.
type menuState struct {
	tick    int64
	batches int
}

// checkMenuReach closes the menu of the player if it is out of reach, as
// Java's stillValid does every tick: the box of the block within Java's
// block range (4.5, 5 in creative) and the Buffer of Menu (4), the entity
// within its entity range (3, 5 in creative) and the buffer.
//
// The client of Bedrock opens a menu from farther than Java's range: it
// clicks a block 12 blocks away in creative, and BlockReach lets it. So a
// menu is never closed for a distance the client was let open it from: the
// reach of a block is the more of Java's with the buffer and that of
// BlockReach, and of an entity that of EntityReach, while the check is on.
// Without it, a creative player that opened a chest from 10 blocks had it
// closed in the same tick, which it saw as the chest not opening.
func isBlockContainerMenu(k menu.Kind) bool {
	switch k {
	case menu.Generic, menu.Furnace, menu.BlastFurnace, menu.Smoker, menu.BrewingStand, menu.Hopper, menu.Crafter:
		return true
	default:
		return false
	}
}

func (p *Player) checkMenuReach() {
	m := p.Menu()
	if m == nil || m.Kind() == menu.Virtual {
		return
	}
	if m.Entity() == nil && isBlockContainerMenu(m.Kind()) {
		b, loaded := p.tx.BlockLoaded(m.Pos())
		c, ok := b.(block.Container)
		if !loaded || !ok || c.Inventory(p.tx, m.Pos()) != m.Inventory() {
			p.closeMenu(p.tx, false)
			return
		}
	}
	var entityTarget world.Entity
	if h := m.Entity(); h != nil {
		e, ok := h.Entity(p.tx)
		if !ok {
			p.closeMenu(p.tx, false)
			return
		}
		entityTarget = e
	}
	ac := p.anticheat()
	if !p.checks(ac, anticheat.Menu) {
		return
	}
	eyes := entity.EyePosition(p)
	creative := p.GameMode().CreativeInventory()
	var dist, reach float64
	if entityTarget != nil {
		dist = distanceToBox(eyes, entityTarget.H().Type().BBox(entityTarget).Translate(entityTarget.Position()))
		reach = menuEntityRange
		if creative {
			reach = menuCreativeEntityRange
		}
		reach = p.menuReach(reach, anticheat.EntityReach, ac.conf.EntityReach)
	} else {
		dist = distanceToBox(eyes, cube.Box(0, 0, 0, 1, 1, 1).Translate(m.Pos().Vec3()))
		reach = menuBlockRange
		if creative {
			reach = menuCreativeBlockRange
		}
		reach = p.menuReach(reach, anticheat.BlockReach, ac.conf.BlockReach)
	}
	if dist <= reach {
		return
	}
	if p.violate(ac, anticheat.Menu, "distance", dist-reach, fmt.Sprintf("%.2f > %.2f from the menu", dist, reach)) == anticheat.Cancel {
		p.closeMenu(p.tx, false)
	}
}

// menuReach returns how far from a menu the player may be for it to stay
// open: java, the reach of Java for what the menu is open for, and the
// Buffer of Menu; or, with the check passed on for the player, the reach
// of its settings, if more.
func (p *Player) menuReach(base float64, check anticheat.Check, s anticheat.ReachSettings) float64 {
	ac := p.anticheat()
	reach := base + ac.conf.Menu.Buffer
	if p.checks(ac, check) {
		reach = max(reach, p.reachOf(s))
	}
	return reach
}

// menuRefusal returns what the batch of menu operations of the client of
// the player that starts now fails with: nil but beyond RequestsPerTick
// batches in a tick, a violation of Menu.
func (p *Player) menuRefusal() error {
	ac, end := p.beginAction()
	defer end()
	if !p.checks(ac, anticheat.Menu) {
		return nil
	}
	s := &ac.menu
	if s.tick != p.tickCount {
		s.tick, s.batches = p.tickCount, 0
	}
	s.batches++
	limit := ac.conf.Menu.RequestsPerTick
	if s.batches <= limit {
		return nil
	}
	if p.violate(ac, anticheat.Menu, "requests", float64(s.batches-limit), fmt.Sprintf("%d menu requests in a tick > %d", s.batches, limit)) == anticheat.Log {
		return nil
	}
	return errMenuFlood
}
