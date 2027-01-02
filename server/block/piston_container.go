package block

import (
	"sync"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
)

func prepareMovedContainer(pos cube.Pos, b world.Block, tx *world.Tx) world.Block {
	if cb, ok := b.(chestBlock); ok {
		data := cb.chestData()
		if data.paired {
			pairPos := data.pairPos(pos)
			if _, loaded := tx.BlockLoaded(pairPos); loaded {
				if ch, pair, ok := data.unpair(tx, pos, cb); ok {
					cb = ch
					tx.SetBlock(pairPos, pair, nil)
				} else {
					data.paired = false
					data.pairInv = nil
					cb = cb.withChestData(data)
				}
			} else {
				data.paired = false
				data.pairInv = nil
				cb = cb.withChestData(data)
			}
		}
		return cb
	}
	if br, ok := b.(Barrel); ok {
		br.Open = false
		return br
	}
	return b
}

func clearMutexViewers(inv *inventory.Inventory, mu *sync.Mutex, viewers map[ContainerViewer]struct{}) {
	var closers []interface{ CloseMenu(bool) }
	if mu != nil {
		mu.Lock()
		for v := range viewers {
			if cl, ok := v.(interface{ CloseMenu(bool) }); ok {
				closers = append(closers, cl)
			}
		}
		clear(viewers)
		mu.Unlock()
	}
	if inv != nil {
		inv.Clear()
	}
	for _, cl := range closers {
		cl.CloseMenu(false)
	}
}

func detachAndClearMovedContainer(pos cube.Pos, b world.Block, oldPairInv *inventory.Inventory, tx *world.Tx) {
	clearInvAndViewers := func(inv *inventory.Inventory, mu *sync.RWMutex, viewers map[ContainerViewer]struct{}) {
		if inv != nil {
			inv.Clear()
		}
		if mu == nil {
			return
		}
		mu.Lock()
		// ContainerViewer implementations are typically sessions whose
		// CloseMenu takes (*menu.Menu, bool), which server/block cannot import;
		// player.checkMenuReach closes stale menus on the server side.
		var closers []interface{ CloseMenu(bool) }
		for v := range viewers {
			if cl, ok := v.(interface{ CloseMenu(bool) }); ok {
				closers = append(closers, cl)
			}
		}
		clear(viewers)
		mu.Unlock()
		for _, cl := range closers {
			cl.CloseMenu(false)
		}
	}
	clearSmelter := func(s *smelter) {
		clearMutexViewers(s.inventory, &s.mu, s.viewers)
		s.ResetExperience()
	}
	clearBrewer := func(br *brewer) {
		clearMutexViewers(br.inventory, &br.mu, br.viewers)
	}
	if cb, ok := b.(chestBlock); ok {
		data := cb.chestData()
		if oldPairInv != nil {
			oldPairInv.Clear()
		}
		if data.inventory != nil {
			data.inventory.Clear()
		}
		closeChestViewers(data, tx, pos)
		return
	}
	switch c := b.(type) {
	case Barrel:
		clearInvAndViewers(c.inventory, c.viewerMu, c.viewers)
	case Furnace:
		if c.smelter != nil {
			clearSmelter(c.smelter)
		}
	case BlastFurnace:
		if c.smelter != nil {
			clearSmelter(c.smelter)
		}
	case Smoker:
		if c.smelter != nil {
			clearSmelter(c.smelter)
		}
	case BrewingStand:
		if c.brewer != nil {
			clearBrewer(c.brewer)
		}
	case ShulkerBox:
		if c.inventory != nil {
			c.inventory.Clear()
		}
		if c.viewerMu != nil {
			c.viewerMu.Lock()
			hasViewers := len(c.viewers) != 0
			clear(c.viewers)
			c.viewerMu.Unlock()
			if hasViewers && tx != nil {
				viewers := tx.Viewers(pos.Vec3())
				for _, v := range viewers {
					v.ViewBlockAction(pos, CloseAction{})
				}
				tx.ReleaseViewers(viewers)
			}
		}
	case Hopper:
		clearInvAndViewers(c.inventory, c.viewerMu, c.viewers)
	case Dispenser:
		clearInvAndViewers(c.inventory, c.viewerMu, c.viewers)
	case Dropper:
		clearInvAndViewers(c.inventory, c.viewerMu, c.viewers)
	case Crafter:
		clearInvAndViewers(c.inventory, c.viewerMu, c.viewers)
	}
}
