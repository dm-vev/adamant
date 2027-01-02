package player

import (
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// OpenBlockContainer opens the menu of the block at the position passed: its
// container, such as that of a chest, or its screen, such as that of a
// crafting table, which the client of the player is shown. A menu the player
// had open closes first, unless it is open for that position already.
// OpenBlockContainer does nothing if the player has no client.
func (p *Player) OpenBlockContainer(pos cube.Pos, tx *world.Tx) {
	if tx.Closed() {
		return
	}
	switch tx.Block(pos).(type) {
	case block.Chest, block.TrappedChest, block.CopperChest, block.EnderChest, block.Barrel, block.ShulkerBox:
		// The blocks of these containers anger the piglins that see a
		// player open them, as PiglinAi.angerNearbyPiglins.
		entity.AngerNearbyPiglins(tx, p, true)
	}
	if !p.hasClient() {
		return
	}
	if m := p.Menu(); m != nil && m.Entity() == nil && m.Kind() != menu.Virtual && m.Pos() == pos && p.menuWorld == tx.World() {
		p.logMenuIgnored("block", pos)
		return
	}
	p.closeMenu(tx, false)
	m := menu.OpenBlock(tx, pos, p.c, p.enderChest)
	if m.Kind() != menu.Lectern {
		// The client sends no close for a lectern: the player keeps no
		// menu open for it.
		p.menu.Store(m)
		p.menuWorld = tx.World()
	}
	p.c.OpenMenu(m, tx)
}

// OpenEntityContainer opens inv, the inventory of the entity e, such as a
// chest minecart, as a container of the kind passed. A menu the player had
// open closes first, unless it is open for e already. It does nothing if
// the player has no client.
func (p *Player) OpenEntityContainer(e world.Entity, inv *inventory.Inventory, kind entity.ContainerKind, tx *world.Tx) {
	if tx.Closed() || e == nil || inv == nil {
		return
	}
	if _, mount := e.(*entity.Mount); !mount {
		// ContainerEntity.interactWithContainerVehicle angers piglins.
		entity.AngerNearbyPiglins(tx, p, true)
	}
	if !p.hasClient() {
		return
	}
	if m := p.Menu(); m != nil && m.Kind() == menu.Entity && m.Entity() == e.H() && p.menuWorld == tx.World() {
		p.logMenuIgnored("entity", e.Position())
		return
	}
	p.closeMenu(tx, false)
	m := menu.OpenEntity(e, inv, kind, p.c)
	p.menu.Store(m)
	p.menuWorld = tx.World()
	p.c.OpenMenu(m, tx)
}

// OpenVirtualContainer opens inv as a virtual container GUI (chest, double
// chest, or hopper) with a custom title for this player without modifying any
// blocks in the world. Real blocks at the temporary virtual positions are
// restored to the client when the menu closes.
func (p *Player) OpenVirtualContainer(inv *inventory.Inventory, kind menu.VirtualKind, title string, onClose func(tx *world.Tx), tx *world.Tx) {
	if !p.hasClient() || inv == nil || tx.Closed() {
		return
	}
	p.closeMenu(tx, false)
	positions := virtualMenuPositions(p.Position(), tx.Range(), kind)
	m := menu.OpenVirtual(positions, inv, kind, title, p.c, onClose)
	p.menu.Store(m)
	p.menuWorld = tx.World()
	p.c.OpenMenu(m, tx)
}

func virtualMenuPositions(playerPos mgl64.Vec3, r cube.Range, kind menu.VirtualKind) []cube.Pos {
	base := cube.PosFromVec3(playerPos)
	y := base[1] + 3
	if y > r.Max() {
		y = base[1] - 3
	}
	if y < r.Min() {
		y = r.Min()
	}
	if y > r.Max() {
		y = r.Max()
	}
	p0 := cube.Pos{base[0], y, base[2]}
	if kind == menu.VirtualDoubleChest {
		return []cube.Pos{p0, p0.Add(cube.Pos{1, 0, 0})}
	}
	return []cube.Pos{p0}
}

// OpenMerchant opens the trades of merchant, the entity e, and shows the
// client of the player its offers. A menu the player had open closes first,
// unless it is open for e already. It does nothing if the player has no
// client, if the offers cannot be had, or if the merchant does not agree to
// trade.
func (p *Player) OpenMerchant(e world.Entity, merchant entity.Merchant, tx *world.Tx) {
	if !p.hasClient() || tx.Closed() || e == nil || merchant == nil {
		return
	}
	if m := p.Menu(); m != nil && m.Kind() == menu.Merchant && m.Entity() == e.H() && p.menuWorld == tx.World() {
		p.logMenuIgnored("merchant", e.Position())
		return
	}
	offers, err := merchant.MerchantOffersFor(p)
	if err != nil {
		p.log.Error("failed to load merchant offers", "err", err)
		p.Message("Merchant offers are temporarily unavailable.")
		return
	}
	if len(offers) == 0 {
		return
	}
	p.closeMenu(tx, false)
	m, ok := menu.OpenMerchant(e, merchant, p.H())
	if !ok {
		return
	}
	p.menu.Store(m)
	p.menuWorld = tx.World()
	p.c.OpenMenu(m, tx)
	p.c.ViewTrades(m, merchant, offers)
}

// Menu returns the menu the player has open, nil if none. It may be called
// from any goroutine.
func (p *Player) Menu() *menu.Menu {
	return p.menu.Load()
}

// A Player is the owner of the batches of its menus.
var _ menu.Owner = (*Player)(nil)

// BeginMenu starts a batch of operations on the inventories of the player and
// its open menu, whose slots n names as the caller's protocol does. The
// batch runs within the transaction of the player and ends with its Commit
// or Rollback.
func (p *Player) BeginMenu(n menu.Namer) *menu.Tx {
	p.menuTx.Store(true)
	if p.menuDone == nil {
		d := p.playerData
		p.menuDone = func() { d.menuTx.Store(false) }
	}
	return menu.Begin(menu.Opts{
		Tx:     p.tx,
		Owner:  p,
		Inv:    menu.Inventories{Main: p.inv, OffHand: p.offHand, EnderChest: p.enderChest, UI: p.ui, Armour: p.armour},
		Menu:   p.Menu(),
		Viewer: p.client(),
		Name:   n,
		Log:    p.log,
		Done:   p.menuDone,
		Refuse: p.menuRefusal(),
	})
}

// CloseMenu closes the menu the player has open, if any: as its client
// closed it, or, when clientRequested is false, as the server closes it,
// which the client is shown.
func (p *Player) CloseMenu(clientRequested bool) {
	p.closeMenu(p.tx, clientRequested)
}

// CloseMenuInTx closes the menu the player has open using tx, if any.
func (p *Player) CloseMenuInTx(tx *world.Tx, clientRequested bool) {
	p.closeMenu(tx, clientRequested)
}

// closeMenu closes the menu the player has open in tx, if any: the client
// is shown the close first, and the menu then releases what it held, such
// as the viewer of a chest or the trade of a villager.
func (p *Player) closeMenu(tx *world.Tx, clientRequested bool) {
	menuWorld := p.menuWorld
	p.menuWorld = nil
	m := p.menu.Swap(nil)
	if m == nil {
		return
	}
	p.client().CloseMenu(m, clientRequested)
	if tx == nil || tx.Closed() || (menuWorld != nil && tx.World() != menuWorld) {
		return
	}
	if m.Kind() == menu.Virtual {
		for _, pos := range m.VirtualPositions() {
			b, loaded := tx.BlockLoaded(pos)
			if !loaded {
				continue
			}
			p.client().ViewBlockUpdate(pos, b, 0)
			if liq, ok := tx.Liquid(pos); ok {
				p.client().ViewBlockUpdate(pos, liq, 1)
			}
		}
	}
	m.Close(tx, p.H())
}
