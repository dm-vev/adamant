package player

import (
	"io"
	"log/slog"
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestRound2ElytraStopsOnUnequipAndDeathAndAnticheat(t *testing.T) {
	w := traceWorld(t)
	start := laneStart(laneStone).Add(mgl64.Vec3{0, 20, 0})
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), start, func(tx *world.Tx, p *Player) {
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1))
		p.StartGliding()
		if !p.Gliding() {
			t.Fatal("expected player to be gliding")
		}
		// Unequip elytra: anticheat must immediately stop exempting the player.
		p.Armour().SetChestplate(item.Stack{})
		if p.elytraGliding() {
			t.Fatal("elytraGliding() = true with empty chestplate")
		}
		ac := p.anticheat()
		m := client.Move{Position: start.Add(mgl64.Vec3{0, 5, 0})}
		if !p.ascendJudged(ac, m) {
			t.Fatal("expected Ascend to judge player after elytra unequip")
		}
		if !p.speedJudged(ac, m) {
			t.Fatal("expected Speed to judge player after elytra unequip")
		}
		// Tick stops gliding when chestplate is removed.
		p.tickFallFlying()
		if p.Gliding() {
			t.Fatal("expected tickFallFlying to stop gliding without elytra")
		}

		// Death stops gliding even with keep_inventory.
		p.Armour().SetChestplate(item.NewStack(item.Elytra{}, 1))
		p.StartGliding()
		if err := tx.World().SetGameRule("keep_inventory", true); err != nil {
			t.Fatal(err)
		}
		p.kill(entity.VoidDamageSource{})
		if p.Gliding() {
			t.Fatal("expected kill to stop gliding")
		}
	})
}

func TestRound2SwingArmDoesNotOverwriteLongerBlockingDelay(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.SetBlockingDelay(5 * time.Second)
		p.SwingArm()
		if got := p.BlockingDelay(); got < 4*time.Second {
			t.Fatalf("SwingArm overwrote axe shield disable delay: got %v, want 5s", got)
		}
		// Shorter delay is still raised to SwingArm's 300ms.
		p.SetBlockingDelay(0)
		p.SwingArm()
		if got := p.BlockingDelay(); got != 300*time.Millisecond {
			t.Fatalf("SwingArm blocking delay = %v, want 300ms", got)
		}
	})
}

func TestRound2CrossDimensionRespawnRespectsOverworldBed(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dims := map[world.Dimension]*world.World{}
	var overworld *world.World
	owConf := world.Config{
		Log: log,
		PortalDestination: func(dim world.Dimension) *world.World {
			return dims[dim]
		},
	}
	owConf.DefaultWorld = func() *world.World { return overworld }
	overworld = owConf.New()
	dims[world.Overworld] = overworld
	t.Cleanup(func() { _ = overworld.Close() })

	nether := world.Config{
		Log:               log,
		Dim:               world.Nether,
		PortalDestination: func(dim world.Dimension) *world.World { return dims[dim] },
		DefaultWorld:      func() *world.World { return overworld },
	}.New()
	dims[world.Nether] = nether
	t.Cleanup(func() { _ = nether.Close() })

	bedPos := cube.Pos{20, 64, 20}
	safePos := cube.Pos{19, 64, 20}
	<-overworld.Exec(func(tx *world.Tx) {
		tx.SetBlock(bedPos, block.Bed{Facing: cube.East, Head: true}, nil)
		tx.SetBlock(bedPos.Side(cube.FaceWest), block.Bed{Facing: cube.East}, nil)
		tx.SetBlock(safePos.Side(cube.FaceDown), block.Stone{}, nil)
	})

	id := uuid.New()
	handle := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}, ID: id}.New(Type, Config{
		Client:           clienttest.New(),
		Position:         mgl64.Vec3{0.5, 64, 0.5},
		UUID:             id,
		GameMode:         world.GameModeSurvival,
		RespawnDimension: world.Overworld,
		RespawnPosition:  bedPos,
		HasRespawnPoint:  true,
	})
	<-nether.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(handle).(*Player)
		p.addHealth(-p.MaxHealth())
		p.respawn(nil)
	})
	<-overworld.Exec(func(tx *world.Tx) {
		e, ok := handle.Entity(tx)
		if !ok {
			t.Fatal("player dying in Nether did not respawn in Overworld at bed")
		}
		if e.Position().Sub(safePos.Vec3Middle()).Len() > 2.5 {
			t.Fatalf("player respawned at %v, want near bed safe spawn %v", e.Position(), safePos.Vec3Middle())
		}
	})
}

func TestRound2CheckMenuReachClosesDeadEntityWhenMenuCheckDisabled(t *testing.T) {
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

func TestRound2KineticSpearBreakCancelsUseAndStopsLoop(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.data.Rot = cube.Rotation{-90, 0} // facing +x
		p.data.Vel = mgl64.Vec3{1.0, 0, 0} // fast charge
		c1 := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)
		c2 := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4.8, tickBenchmarkGround + 0.5, 0.5}})).(entity.Living)

		spear := item.NewStack(item.Spear{Tier: item.ToolTierWood}, 1)
		almostBroken := spear.Damage(spear.Durability() - 1)
		p.SetHeldItems(almostBroken, item.Stack{})
		p.startItemUse(almostBroken)
		p.usingTicks = 40
		p.tryKineticWeapon(spear.Item().(item.KineticWeapon))
		if p.usingItem {
			t.Fatal("expected broken kinetic spear to cancel item use")
		}
		if held, _ := p.HeldItems(); !held.Empty() {
			t.Fatalf("expected kinetic spear to break, got %v", held)
		}
		c1Hit := c1.Health() < c1.MaxHealth()
		c2Hit := c2.Health() < c2.MaxHealth()
		if c1Hit == c2Hit {
			t.Fatalf("expected exactly one target hit before spear broke: c1=%v/%v c2=%v/%v", c1.Health(), c1.MaxHealth(), c2.Health(), c2.MaxHealth())
		}
	})
}

func TestRound2JumpBoostAddsToBaseVelocity(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.onGround = true
		p.AddEffect(effect.New(effect.JumpBoost, 1, 10*time.Second))
		p.Jump()
		if math.Abs(p.Velocity()[1]-0.52) > 1e-6 {
			t.Fatalf("Jump Boost I Y velocity = %v, want 0.52", p.Velocity()[1])
		}
	})
}

func TestRound2TickFireReturnsEarlyAfterExtinguish(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.SetOnFire(time.Millisecond * 50) // 1 tick remaining
		before := p.Health()
		p.tickFire()
		if p.OnFireDuration() != 0 {
			t.Fatalf("expected fire extinguished, got %v", p.OnFireDuration())
		}
		if p.Health() != before {
			t.Fatalf("phantom fire damage after extinguish: health %v -> %v", before, p.Health())
		}
	})
}

func TestRound2ZeroDeltaMoveDoesNotSetOnGround(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround + 10, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.onGround = false
		p.Move(mgl64.Vec3{}, 0, 0)
		if p.OnGround() {
			t.Fatal("Move(0,0,0) forced onGround=true in mid-air")
		}
	})
}

func TestRound2UnloadedBowAllowsOffHandShield(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.SetHeldItems(item.NewStack(item.Bow{}, 1), item.NewStack(item.Shield{}, 1))
		p.UseItem()
		if holding, using := p.Blocking(); !holding || !using {
			t.Fatalf("unloaded bow blocked off-hand shield use: Blocking()=(%v, %v)", holding, using)
		}
	})
}
