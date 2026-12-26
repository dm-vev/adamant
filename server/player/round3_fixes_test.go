package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type round3RespawnOverrideHandler struct {
	NopHandler
	overridePos   mgl64.Vec3
	overrideWorld *world.World
}

func (h *round3RespawnOverrideHandler) HandleRespawn(_ *Player, pos *mgl64.Vec3, w **world.World) {
	*pos = h.overridePos
	if h.overrideWorld != nil {
		*w = h.overrideWorld
	}
}

func TestRound3TakeLecternBookRequiresEditing(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		lecternPos := cube.PosFromVec3(pos).Add(cube.Pos{1, 0, 0})
		tx.SetBlock(lecternPos, block.Lectern{Book: item.NewStack(item.WrittenBook{}, 1)}, nil)
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeAdventure, Client: clienttest.New()})).(*Player)
		if err := p.TakeLecternBook(lecternPos); err == nil {
			t.Fatal("adventure-mode player was allowed to take lectern book")
		}
		if tx.Block(lecternPos).(block.Lectern).Book.Empty() {
			t.Fatal("lectern book was removed by adventure-mode player")
		}
		p.SetGameMode(world.GameModeSurvival)
		if err := p.TakeLecternBook(lecternPos); err != nil {
			t.Fatalf("survival-mode player failed to take lectern book: %v", err)
		}
		if !tx.Block(lecternPos).(block.Lectern).Book.Empty() {
			t.Fatal("lectern book was not removed by survival-mode player")
		}
	})
}

func TestRound3RespawnOverrideAndStaleRespawnCleared(t *testing.T) {
	overworld := world.Config{Synchronous: true, Dim: world.Overworld}.New()
	nether := world.Config{Synchronous: true, Dim: world.Nether}.New()
	t.Cleanup(func() {
		_ = nether.Close()
		_ = overworld.Close()
	})

	overridePos := mgl64.Vec3{12.5, 70, 12.5}
	h := world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(Type, Config{
		Position: mgl64.Vec3{0.5, 65, 0.5},
		GameMode: world.GameModeSurvival,
		Client:   clienttest.New(),
	})

	// Same-dim stale respawn point is cleared on respawn (but NOT lost before respawn message).
	<-overworld.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(h).(*Player)
		p.hasRespawnPoint = true
		p.respawnDimension = world.Overworld
		p.respawnPosition = cube.Pos{5, 65, 5} // no bed here
		p.kill(entity.VoidDamageSource{})
		if !p.hasRespawnPoint {
			t.Fatal("kill() cleared hasRespawnPoint prematurely before respawn notification")
		}
		p.respawn(nil)
		if p.hasRespawnPoint || p.respawnDimension != nil {
			t.Fatalf("expected stale respawn point cleared, got has=%v dim=%v", p.hasRespawnPoint, p.respawnDimension)
		}
	})

	// HandleRespawn override is preserved even when player has a stale cross-dim respawn point.
	<-overworld.Exec(func(tx *world.Tx) {
		p, ok := h.Entity(tx)
		if !ok {
			t.Fatal("player missing in overworld")
		}
		pl := p.(*Player)
		pl.Handle(&round3RespawnOverrideHandler{overridePos: overridePos})
		pl.hasRespawnPoint = true
		pl.respawnDimension = world.Nether
		pl.respawnPosition = cube.Pos{2, 65, 2}
		pl.kill(entity.VoidDamageSource{})
		pl.respawn(nil)
		if pl.Position() != overridePos {
			t.Fatalf("respawn override clobbered: got %v, want %v", pl.Position(), overridePos)
		}
		if pl.hasRespawnPoint || pl.respawnDimension != nil {
			t.Fatalf("expected unreachable respawn point cleared, got has=%v dim=%v", pl.hasRespawnPoint, pl.respawnDimension)
		}
	})
}

func TestRound3AnticheatUsesElytraGliding(t *testing.T) {
	w := traceWorld(t)
	start := laneStart(laneStone).Add(mgl64.Vec3{0, 20, 0})
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), start, func(tx *world.Tx, p *Player) {
		p.gliding = true
		p.Armour().SetChestplate(item.Stack{}) // no elytra!
		if !p.movementCheckRule() {
			t.Fatal("movementCheckRule ignored missing elytra when raw p.gliding was true")
		}
		// Limit must be normal (10.0), NOT gliding (17.0).
		tooQuick, _, bound := p.movedTooQuickly(p.anticheat(), mgl64.Vec3{12, 0, 0})
		if !tooQuick || bound > 11 {
			t.Fatalf("movedTooQuickly used gliding limit without elytra: tooQuick=%v bound=%v", tooQuick, bound)
		}
	})
}

func TestRound3KineticCooldownAfterConditions(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.kineticRecent = make(map[*world.EntityHandle]int64)
		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: pos.Add(mgl64.Vec3{2, 0, 0})})).(entity.Living)
		spear := item.Spear{Tier: item.ToolTierIron}
		info := spear.KineticWeaponInfo()
		// Zero speed: no dismount/knockback/damage should trigger, so cooldown must NOT be recorded.
		p.applyKineticHit(spear, info, target, 0, 0, mgl64.Vec3{1, 0, 0}, 42)
		if _, recorded := p.kineticRecent[target.H()]; recorded {
			t.Fatal("kineticRecent recorded cooldown even though no kinetic condition matched")
		}
	})
}

func TestRound3PvpFalseBlocksProjectileSpearAndSweep(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		if err := tx.World().SetGameRule("pvp", false); err != nil {
			t.Fatal(err)
		}
		p1Pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p2Pos := mgl64.Vec3{2.5, tickBenchmarkGround, 0.5}
		p1 := tx.AddEntity(world.EntitySpawnOpts{Position: p1Pos, Rotation: cube.Rotation{-90, 0}}.New(Type, Config{Position: p1Pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p2 := tx.AddEntity(world.EntitySpawnOpts{Position: p2Pos}.New(Type, Config{Position: p2Pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{2.0, tickBenchmarkGround, 0.5}})).(entity.Living)

		// Projectile damage from p1 to p2 must be blocked.
		if _, hurt := p2.Hurt(5, entity.ProjectileDamageSource{Owner: p1}); hurt {
			t.Fatal("pvp=false failed to block projectile damage between players")
		}
		// Self-damage must NOT be blocked by pvp=false.
		if _, hurt := p1.Hurt(1, entity.ProjectileDamageSource{Owner: p1}); !hurt {
			t.Fatal("pvp=false unexpectedly blocked self projectile damage")
		}

		// Sweep attack hitting cow next to p2 must not hurt or knock back p2.
		p2HP := p2.Health()
		p2Vel := p2.Velocity()
		p1.onGround = true
		p1.sweepAttack(cow, item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1), 6, 1, false)
		if p2.Health() != p2HP || p2.Velocity() != p2Vel {
			t.Fatalf("pvp=false sweep affected player: hp %v->%v vel %v->%v", p2HP, p2.Health(), p2Vel, p2.Velocity())
		}

		// Piercing spear attack must skip p2.
		p1.SetHeldItems(item.NewStack(item.Spear{Tier: item.ToolTierIron}, 1), item.Stack{})
		p1.attackPiercingWeapon(item.Spear{Tier: item.ToolTierIron}.PiercingWeaponInfo())
		if p2.Health() != p2HP || p2.Velocity() != p2Vel {
			t.Fatalf("pvp=false piercing spear affected player: hp %v->%v vel %v->%v", p2HP, p2.Health(), p2Vel, p2.Velocity())
		}
	})
}

func TestRound3SwimmingAndClipBoxValidation(t *testing.T) {
	w := traceWorld(t)
	start := laneStart(laneStone)
	withCheckedPlayer(t, w, clienttest.New(), anticheat.Default(), start, func(tx *world.Tx, p *Player) {
		p.StartSwimming()
		if p.Swimming() {
			t.Fatal("StartSwimming allowed swimming on dry land")
		}
		// Raw client posture flags must NOT shrink clipBox on open dry land.
		standing := Type.BBox(p)
		for _, tc := range []struct {
			name string
			m    client.Move
		}{
			{"gliding", client.Move{Gliding: true}},
			{"swimming", client.Move{Swimming: true}},
			{"crawling", client.Move{Crawling: true}},
		} {
			got := p.clipBox(tc.m)
			if got != standing {
				t.Fatalf("clipBox(%s) shrank hitbox on dry open land: got %v, want %v", tc.name, got, standing)
			}
		}
		// In water, StartSwimming and clipBox swimming work.
		tx.SetLiquid(cube.PosFromVec3(start), block.Water{Still: true, Depth: 8})
		if got := p.clipBox(client.Move{Swimming: true}); got.Max()[1] > 0.61 {
			t.Fatalf("clipBox(swimming) did not allow 0.6 height in water: %v", got)
		}
		p.StartSwimming()
		if !p.Swimming() {
			t.Fatal("StartSwimming failed while touching water")
		}
		// Remove water and tick: swimming stops.
		tx.SetLiquid(cube.PosFromVec3(start), nil)
		p.tickSwimming()
		if p.Swimming() {
			t.Fatal("tickSwimming did not stop swimming after leaving water")
		}
		// Ceiling block forces crawling clipBox.
		tx.SetBlock(cube.PosFromVec3(start).Add(cube.Pos{0, 1, 0}), block.Stone{}, nil)
		if got := p.clipBox(client.Move{Crawling: true}); got.Max()[1] > 0.61 {
			t.Fatalf("clipBox(crawling) did not allow 0.6 height under ceiling: %v", got)
		}
	})
}

func TestRound3TeleportToWorldCleansUpBedAndRiding(t *testing.T) {
	w1 := world.Config{Synchronous: true, Dim: world.Overworld}.New()
	w2 := world.Config{Synchronous: true, Dim: world.Nether}.New()
	t.Cleanup(func() {
		_ = w2.Close()
		_ = w1.Close()
	})
	var bedHead cube.Pos
	var h *world.EntityHandle
	<-w1.Exec(func(tx *world.Tx) {
		w1.SetTime(18000)
		pos := mgl64.Vec3{0.5, 65, 0.5}
		h = world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})
		p := tx.AddEntity(h).(*Player)
		bedHead = sleepInBed(t, tx, p, block.Bed{Facing: cube.North})
		if !tx.Block(bedHead).(block.Bed).Occupied {
			t.Fatal("expected bed head to be occupied")
		}
		boat := tx.AddEntity(entity.NewBoat(world.EntitySpawnOpts{Position: pos}, 0))
		p.SetRiding(boat.H())
		p.TeleportToWorld(tx, w2, mgl64.Vec3{2.5, 70, 2.5})
	})
	<-w1.Exec(func(tx *world.Tx) {
		if tx.Block(bedHead).(block.Bed).Occupied {
			t.Fatal("TeleportToWorld left bed permanently occupied")
		}
	})
	<-w2.Exec(func(tx *world.Tx) {
		ent, ok := h.Entity(tx)
		if !ok {
			t.Fatal("player did not arrive in destination world")
		}
		p := ent.(*Player)
		if p.Riding() != nil {
			t.Fatalf("TeleportToWorld left stale cross-world Riding handle: %v", p.Riding())
		}
		_ = p.Close()
	})
}

// Keep unused imports check clean if needed.
var _ = time.Second
