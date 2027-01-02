package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// TestMenuClosesWhenThePlayerDies checks that a menu does not outlive its
// player's death, as Java's ServerPlayer.die closes the container: a player
// that respawned near the chest would otherwise find the request to open it
// ignored as a menu open already.
func TestMenuClosesWhenThePlayerDies(t *testing.T) {
	withBreaker(t, anticheat.Default(), func(tx *world.Tx, p *Player, r *clienttest.Recorder, h *violationRecorder, tick func(int)) {
		chest := cube.Pos{1, 100, 0}
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil {
			t.Fatal("the chest did not open")
		}
		p.Hurt(1000, entity.FreezeDamageSource{})
		if p.Menu() != nil {
			t.Fatal("the menu is open after the player died")
		}
		closes := r.CallsTo("CloseMenu")
		if len(closes) != 1 || closes[0].Args[1] != false {
			t.Fatalf("closes %v, want one by the server", closes)
		}
	})
}

// TestMenuOpensAgainInTheWorldThePlayerArrivedIn checks that a menu opened in
// another world does not make the request to open the chest at the same
// position ignored as a menu open already: a player that travelled through a
// portal with a chest open, and clicks the chest at the same coordinates.
func TestMenuOpensAgainInTheWorldThePlayerArrivedIn(t *testing.T) {
	w, _ := clientTestWorld(t)
	other, _ := clientTestWorld(t)
	r := clienttest.New()
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		chest := cube.Pos{1, 100, 0}
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil {
			t.Fatal("the chest did not open")
		}
		// The menu was opened in the other world: the player has arrived in
		// this one since.
		p.menuWorld = other
		p.OpenBlockContainer(chest, tx)
		if got := len(r.CallsTo("OpenMenu")); got != 2 {
			t.Fatalf("the chest opened %d times, want 2: the request in the new world was ignored", got)
		}
		closes := r.CallsTo("CloseMenu")
		if len(closes) != 1 || closes[0].Args[1] != false {
			t.Fatalf("closes %v, want the menu of the other world closed by the server", closes)
		}
	})
}

// TestMenuClosesWhenThePlayerIsTransferred checks that a player taken to
// another world, as a teleport command run in another dimension does, has its
// menu closed in the world it leaves: the block it was open for is not the
// one at its position in the world it arrives in.
func TestMenuClosesWhenThePlayerIsTransferred(t *testing.T) {
	w, _ := clientTestWorld(t)
	other, _ := clientTestWorld(t)
	r := clienttest.New()
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		chest := cube.Pos{1, 100, 0}
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil {
			t.Fatal("the chest did not open")
		}
		p.TeleportToWorld(tx, other, p.Position())
		if p.Menu() != nil {
			t.Fatal("the menu is open after the player was transferred")
		}
		closes := r.CallsTo("CloseMenu")
		if len(closes) != 1 || closes[0].Args[1] != false {
			t.Fatalf("closes %v, want one by the server", closes)
		}
	})
}

func TestCloseMenuClearsMenuWorldAndPortalClosesMenu(t *testing.T) {
	w, _ := clientTestWorld(t)
	r := clienttest.New()
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		chest := cube.Pos{1, 100, 0}
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil || p.menuWorld == nil {
			t.Fatal("expected open menu and menuWorld")
		}
		p.TravelThroughPortal(tx, world.Nether)
		if p.Menu() != nil || p.menuWorld != nil {
			t.Fatalf("portal travel left menu=%v menuWorld=%v", p.Menu(), p.menuWorld)
		}
	})
}

func TestCloseMenuSkipsMismatchedWorldTx(t *testing.T) {
	w, _ := clientTestWorld(t)
	other, _ := clientTestWorld(t)
	r := clienttest.New()
	chest := cube.Pos{1, 100, 0}
	var otherTx *world.Tx
	<-other.Exec(func(tx *world.Tx) {
		tx.SetBlock(chest, block.NewChest(), nil)
		otherTx = tx
	})
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil {
			t.Fatal("chest did not open")
		}
		// Closing with a tx from a different world must not touch otherTx's chest or panic.
		p.closeMenu(otherTx, false)
		if p.Menu() != nil || p.menuWorld != nil {
			t.Fatalf("expected menu cleared after closeMenu, menu=%v menuWorld=%v", p.Menu(), p.menuWorld)
		}
	})
}

func TestCheckMenuReachClosesOrphanedContainer(t *testing.T) {
	off := withPolicy(anticheat.Menu, func(p *anticheat.Policy) { p.Enabled = false })
	withBreaker(t, off, func(tx *world.Tx, p *Player, r *clienttest.Recorder, h *violationRecorder, tick func(int)) {
		chest := cube.Pos{1, 100, 0}
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		if p.Menu() == nil {
			t.Fatal("chest did not open")
		}
		// Break/replace the chest so the menu inventory is orphaned.
		tx.SetBlock(chest, block.Air{}, nil)
		tick(1)
		if p.Menu() != nil {
			t.Fatal("expected orphaned container menu to close even with anticheat Menu disabled")
		}
		// Also test replacing with a new chest (different inventory pointer).
		tx.SetBlock(chest, block.NewChest(), nil)
		p.OpenBlockContainer(chest, tx)
		tx.SetBlock(chest, block.NewChest(), nil)
		tick(1)
		if p.Menu() != nil {
			t.Fatal("expected replaced container menu to close")
		}
	})
}

func TestCheckMenuReachClosesDeadEntityWhenMenuCheckDisabled(t *testing.T) {
	w, _ := clientTestWorld(t)
	r := clienttest.New()
	withClientPlayer(t, w, r, func(tx *world.Tx, p *Player) {
		p.SetGameMode(world.GameModeCreative)
		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: p.Position().Add(mgl64.Vec3{1, 0, 0})}))
		p.OpenEntityContainer(target, inventory.New(27, nil), entity.ContainerMinecartChest, tx)
		if p.Menu() == nil {
			t.Fatal("expected entity container menu to open")
		}
		if err := target.Close(); err != nil {
			t.Fatal(err)
		}
		p.checkMenuReach()
		if p.Menu() != nil {
			t.Fatal("expected menu to close after entity container died even in Creative")
		}
	})
}
