package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/internal/vanilla"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type round3StubPlayer struct {
	world.Entity
	mode world.GameMode
}

func (p *round3StubPlayer) GameMode() world.GameMode { return p.mode }

func (p *round3StubPlayer) HeldItems() (item.Stack, item.Stack) {
	return item.NewStack(item.FlintAndSteel{}, 1), item.Stack{}
}
func (p *round3StubPlayer) SetHeldItems(item.Stack, item.Stack) {}
func (p *round3StubPlayer) UsingItem() bool                     { return false }
func (p *round3StubPlayer) ReleaseItem()                        {}
func (p *round3StubPlayer) UseItem()                            {}

type round3FireChargeUser struct {
	world.Entity
}

func (u *round3FireChargeUser) HeldItems() (item.Stack, item.Stack) {
	return item.NewStack(item.FireCharge{}, 1), item.Stack{}
}
func (u *round3FireChargeUser) SetHeldItems(item.Stack, item.Stack) {}
func (u *round3FireChargeUser) UsingItem() bool                     { return false }
func (u *round3FireChargeUser) ReleaseItem()                        {}
func (u *round3FireChargeUser) UseItem()                            {}

func TestRound3ReturningTridentBypassesBlockAndEntityCollisions(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	var lightningCount int
	w.EntityRegistry().Config().Lightning = func(opts world.EntitySpawnOpts) *world.EntityHandle {
		lightningCount++
		return NewItem(opts, item.NewStack(item.Stick{}, 1))
	}
	mustDo(t, w, func(tx *world.Tx) {
		owner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Cow)
		// Wall directly between trident and owner.
		for y := 64; y <= 67; y++ {
			tx.SetBlock(cube.Pos{3, y, 0}, block.Stone{}, nil)
		}
		th := NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{6.5, 65.5, 0.5}}, owner, item.NewStack(item.Trident{}, 1), 3, 0, true)
		trident := tx.AddEntity(th).(*Ent)
		b := trident.Behaviour().(*tridentBehaviour)
		b.startReturn(tx)
		start := trident.Position()
		m := b.Tick(trident, tx)
		if m == nil {
			t.Fatal("expected non-nil Movement while Loyalty trident returns")
		}
		m.Send()
		if trident.Position()[0] >= start[0] {
			t.Fatalf("returning trident did not move toward owner: start=%v end=%v", start, trident.Position())
		}
		if lightningCount != 0 {
			t.Fatalf("returning Channeling trident triggered %d lightning strikes", lightningCount)
		}
		// Continue ticking straight through the solid wall.
		for range 30 {
			if trident.H().Closed() {
				break
			}
			mv := b.Tick(trident, tx)
			if mv != nil {
				mv.Send()
			}
		}
		if lightningCount != 0 {
			t.Fatalf("returning Channeling trident triggered %d lightning strikes through wall", lightningCount)
		}
		if !trident.H().Closed() {
			t.Fatalf("returning Loyalty trident stalled at %v instead of returning to owner at %v", trident.Position(), owner.Position())
		}
	})
}

func TestRound3FireproofItemsSurviveFireAndLava(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		firePos := cube.Pos{0, 65, 0}
		lavaPos := cube.Pos{4, 65, 0}
		tx.SetBlock(firePos, block.Fire{}, nil)
		tx.SetLiquid(lavaPos, block.Lava{Still: true, Depth: 8})

		ingot := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: firePos.Vec3Middle()}, item.NewStack(item.NetheriteIngot{}, 1))).(*Ent)
		if ingot.Behaviour().(*ItemBehaviour).burnsInHazard(ingot, tx, firePos, lavaPos) {
			t.Fatal("netherite ingot burned in fire/lava")
		}
		if ingot.H().Closed() {
			t.Fatal("netherite ingot entity was closed by fire/lava")
		}

		debris := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: lavaPos.Vec3Middle()}, item.NewStack(block.AncientDebris{}, 1))).(*Ent)
		if debris.Behaviour().(*ItemBehaviour).burnsInHazard(debris, tx, firePos, lavaPos) {
			t.Fatal("ancient debris burned in fire/lava")
		}
		if debris.H().Closed() {
			t.Fatal("ancient debris entity was closed by fire/lava")
		}

		diamond := tx.AddEntity(NewItem(world.EntitySpawnOpts{Position: firePos.Vec3Middle()}, item.NewStack(item.Diamond{}, 1))).(*Ent)
		if !diamond.Behaviour().(*ItemBehaviour).burnsInHazard(diamond, tx, firePos) {
			t.Fatal("non-fireproof diamond did not burn in fire")
		}
	})
}

type round3NoopConfig struct{}

func (round3NoopConfig) Apply(*world.EntityData) {}

func TestRound3GhastFireballDeflectFollowsPlayerLook(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		// Use a stub player entity type registered temporarily via a cow whose EncodeEntity differs? No:
		// ghastFireballBehaviour.Attack checks Type().EncodeEntity() == "minecraft:player".
		// Verify via direct behaviour struct with a mock entity type.
		player := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 65, 0}, Rotation: cube.Rotation{-90, 0}}.New(round3PlayerType{}, round3NoopConfig{}))
		fb := tx.AddEntity(NewGhastFireball(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 66.5, 0}}, nil)).(*Ent)
		b := fb.Behaviour().(*ghastFireballBehaviour)
		b.leftOwner = true
		b.Attack(fb, player, tx)
		// Yaw -90 faces +X (away from player at x=0 toward x=2, NOT back toward x=0).
		vel := fb.Velocity()
		if vel[0] <= 1.0 {
			t.Fatalf("deflected fireball velocity = %v, expected positive X along player look", vel)
		}
		if b.leftOwner {
			t.Fatal("expected deflected fireball to reset leftOwner = false")
		}
		if b.Owner() != player.H() {
			t.Fatal("expected deflected fireball owner to update to deflecting player")
		}
	})
}

type round3PlayerType struct{}

func (round3PlayerType) EncodeEntity() string                        { return "minecraft:player" }
func (round3PlayerType) BBox(world.Entity) cube.BBox                 { return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3) }
func (round3PlayerType) DecodeNBT(map[string]any, *world.EntityData) {}
func (round3PlayerType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (round3PlayerType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &Ent{tx: tx, handle: h, data: d}
}

func TestRound3BreezeDeflectsWrappedProjectiles(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		breezeEnt := tx.AddEntity(NewBreeze(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*breeze)

		trident := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65.5, 0.5}}, nil, item.NewStack(item.Trident{}, 1), 0, 0, false)).(*Ent)
		tb := trident.Behaviour().(*tridentBehaviour)
		tb.leftOwner = true
		m := &Movement{e: trident}
		if !breezeEnt.DeflectProjectile(trident, m, mgl64.Vec3{1, 0, 0}) {
			t.Fatal("breeze failed to deflect wrapped trident")
		}
		if tb.leftOwner {
			t.Fatal("expected breeze deflect to reset trident leftOwner")
		}
		if trident.Velocity()[0] != -1 {
			t.Fatalf("deflected trident velocity = %v, want {-1, 0, 0}", trident.Velocity())
		}

		fb := tx.AddEntity(NewGhastFireball(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65.5, 0.5}}, nil)).(*Ent)
		fbBeh := fb.Behaviour().(*ghastFireballBehaviour)
		fbBeh.leftOwner = true
		if !breezeEnt.DeflectProjectile(fb, &Movement{e: fb}, mgl64.Vec3{0, 0, 2}) {
			t.Fatal("breeze failed to deflect wrapped ghast fireball")
		}
		if fbBeh.leftOwner {
			t.Fatal("expected breeze deflect to reset ghast fireball leftOwner")
		}
		if fb.Velocity()[2] != -2 {
			t.Fatalf("deflected fireball velocity = %v, want {0, 0, -2}", fb.Velocity())
		}
	})
}

func TestRound3PhantomAndCatSpawnersOverworldOnly(t *testing.T) {
	t.Parallel()
	for _, dim := range []world.Dimension{world.Nether, world.End} {
		w := world.Config{Synchronous: true, Dim: dim}.New()
		t.Cleanup(func() { _ = w.Close() })
		spawned := 0
		w.EntityRegistry().Config().SpawnMob = func(string, world.EntitySpawnOpts) *world.EntityHandle {
			spawned++
			return nil
		}
		mustDo(t, w, func(tx *world.Tx) {
			p := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(round3PlayerType{}, round3NoopConfig{}))
			r := vanilla.NewLegacyRandom(1)
			phantomSpawnTick(tx, []world.Entity{p}, &r)
			if _, ok := phantomNextTicks.Load(w); ok {
				t.Fatalf("phantomSpawnTick progressed timer in dimension %v", dim)
			}
			catSpawnTick(tx, &r)
			if _, ok := customSpawnerStates.Load(w); ok {
				t.Fatalf("catSpawnTick progressed timer in dimension %v", dim)
			}
			if spawned != 0 {
				t.Fatalf("unexpected mob spawns in dimension %v: %d", dim, spawned)
			}
		})
	}
}

func TestRound3ZombieVillagerCureAndNoDrowning(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		zv := tx.AddEntity(NewZombieVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*ZombieVillager)
		s := zv.state()
		s.villagerType = "desert"
		s.profession = "farmer"
		s.villagerLevel = 2
		s.offers = []MerchantOffer{{Input: item.NewStack(item.Emerald{}, 1), Output: item.NewStack(item.Bread{}, 6)}}
		zv.finishCure(tx)
		var found *Villager
		for e := range tx.Entities() {
			if v, ok := e.(*Villager); ok {
				found = v
				break
			}
		}
		if found == nil {
			t.Fatal("expected cured zombie villager to spawn a Villager")
		}
		vb := found.Behaviour().(*villagerBehaviour)
		if !vb.finalized {
			t.Fatal("expected cured villager finalized=true to preserve biome variant")
		}
		if !vb.offersGenerated {
			t.Fatal("expected cured villager offersGenerated=true to prevent duplicate trades")
		}
		if vb.villagerType != "desert" || len(vb.offers) != 1 {
			t.Fatalf("unexpected cured villager state: type=%q offers=%d", vb.villagerType, len(vb.offers))
		}

		// Underwater zombie villager must NOT drown/convert into Drowned.
		tx.SetLiquid(cube.Pos{5, 65, 0}, block.Water{Still: true, Depth: 8})
		tx.SetLiquid(cube.Pos{5, 66, 0}, block.Water{Still: true, Depth: 8})
		zv2 := tx.AddEntity(NewZombieVillager(world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 65, 0.5}})).(*ZombieVillager)
		zv2.state().ai.started = true
		zv2.state().drownedConverting = true
		zv2.state().conversionTime = 1
		zv2.state().Tick(zv2.Ent, tx)
		if zv2.H().Closed() {
			t.Fatal("zombie villager converted into drowned underwater")
		}
	})
}

func TestRound3MinecartTNTGameRuleAndItemConsumption(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		if err := tx.World().SetGameRule("tnt_explodes", false); err != nil {
			t.Fatal(err)
		}
		cart := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}.New(entityTNTMinecartType, tntMinecartConf)).(*minecartTNT)
		flintUser := &round3StubPlayer{Entity: cart, mode: world.GameModeSurvival}
		ctx := &item.UseContext{}
		if cart.Interact(tx, flintUser, ctx) {
			t.Fatal("minecartTNT ignited while tnt_explodes=false")
		}
		cart.tnt().Activate(cart.Ent, tx, true)
		if cart.tnt().Ignited() {
			t.Fatal("minecartTNT activated while tnt_explodes=false")
		}
		// Stone directly beside cart must survive explode() when tnt_explodes=false.
		stonePos := cube.Pos{1, 65, 0}
		tx.SetBlock(stonePos, block.Stone{}, nil)
		cart.tnt().explode(cart.Ent, tx, 0)
		if _, stillStone := tx.Block(stonePos).(block.Stone); !stillStone {
			t.Fatal("minecartTNT exploded blocks while tnt_explodes=false")
		}

		// Re-enable tnt_explodes: consumes igniter item and rejects re-ignition.
		if err := tx.World().SetGameRule("tnt_explodes", true); err != nil {
			t.Fatal(err)
		}
		ctx = &item.UseContext{}
		if !cart.Interact(tx, flintUser, ctx) {
			t.Fatal("minecartTNT failed to ignite with flint and steel")
		}
		if ctx.Damage != 1 || !cart.tnt().Ignited() {
			t.Fatalf("expected cart ignited and flint damaged by 1, got ignited=%v damage=%d", cart.tnt().Ignited(), ctx.Damage)
		}
		cart.tnt().fuse = 12
		if cart.Interact(tx, flintUser, &item.UseContext{}) {
			t.Fatal("minecartTNT allowed re-ignition while fuse >= 0")
		}
		if cart.tnt().fuse != 12 {
			t.Fatalf("re-ignition reset fuse from 12 to %d", cart.tnt().fuse)
		}

		// Fire charge consumes 1 count.
		cart2 := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{4.5, 65, 0.5}}.New(entityTNTMinecartType, tntMinecartConf)).(*minecartTNT)
		fcCtx := &item.UseContext{}
		if !cart2.Interact(tx, &round3FireChargeUser{Entity: cart2}, fcCtx) {
			t.Fatal("minecartTNT failed to ignite with fire charge")
		}
		if fcCtx.CountSub != 1 {
			t.Fatalf("fire charge CountSub = %d, want 1", fcCtx.CountSub)
		}
	})
}

func TestRound3PiglinAndBruteZombifyInEnd(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, Dim: world.End}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		p := tx.AddEntity(NewPiglin(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}})).(*Piglin)
		p.data.Data.(*piglinState).conversion = 300
		p.Tick(tx, 1)
		if !p.H().Closed() {
			t.Fatal("piglin did not zombify in The End")
		}

		b := tx.AddEntity(NewPiglinBrute(world.EntitySpawnOpts{Position: mgl64.Vec3{3.5, 65, 0.5}})).(*PiglinBrute)
		b.data.Data.(*piglinState).conversion = 300
		b.Tick(tx, 1)
		if !b.H().Closed() {
			t.Fatal("piglin brute did not zombify in The End")
		}
	})
}

type round3SpectatorLiving struct {
	*Cow
	dead bool
}

func (s *round3SpectatorLiving) GameMode() world.GameMode { return world.GameModeSpectator }
func (s *round3SpectatorLiving) Dead() bool               { return s.dead }

func TestRound3FishingHookIgnoresSpectatorAndDead(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	t.Cleanup(func() { _ = w.Close() })
	mustDo(t, w, func(tx *world.Tx) {
		owner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{10, 65, 0}})).(*Cow)
		hook := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}, Velocity: mgl64.Vec3{0.5, 0, 0}}.New(entityFishingHookType, fishingHookConfig{})).(*Ent)
		b := hook.Behaviour().(*FishingHookBehaviour)

		specType := round3LivingEntityType{name: "minecraft:player", mode: world.GameModeSpectator}
		spec := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.6, 65, 0.5}}.New(specType, round3NoopConfig{}))
		b.checkCollision(hook, tx, owner)
		if b.hookedIn != nil {
			t.Fatalf("fishing hook hooked spectator entity %v", spec.H().Type().EncodeEntity())
		}

		deadType := round3LivingEntityType{name: "minecraft:cow", dead: true}
		_ = tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0.6, 65, 0.5}}.New(deadType, round3NoopConfig{}))
		b.checkCollision(hook, tx, owner)
		if b.hookedIn != nil {
			t.Fatal("fishing hook hooked dead living entity")
		}
	})
}

type round3LivingEntityType struct {
	name string
	mode world.GameMode
	dead bool
}

func (t round3LivingEntityType) EncodeEntity() string { return t.name }
func (t round3LivingEntityType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.4, 0, -0.4, 0.4, 1.8, 0.4)
}
func (t round3LivingEntityType) DecodeNBT(map[string]any, *world.EntityData) {}
func (t round3LivingEntityType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (t round3LivingEntityType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &round3LivingEnt{Ent: &Ent{tx: tx, handle: h, data: d}, mode: t.mode, dead: t.dead}
}

type round3LivingEnt struct {
	*Ent
	mode world.GameMode
	dead bool
}

func (e *round3LivingEnt) GameMode() world.GameMode { return e.mode }
func (e *round3LivingEnt) Dead() bool               { return e.dead }
func (e *round3LivingEnt) Health() float64 {
	if e.dead {
		return 0
	}
	return 20
}
func (e *round3LivingEnt) MaxHealth() float64                               { return 20 }
func (e *round3LivingEnt) SetMaxHealth(float64)                             {}
func (e *round3LivingEnt) Hurt(float64, world.DamageSource) (float64, bool) { return 0, false }
func (e *round3LivingEnt) Heal(float64, world.HealingSource) float64        { return 0 }
func (e *round3LivingEnt) KnockBack(mgl64.Vec3, float64, float64)           {}
func (e *round3LivingEnt) AddEffect(effect.Effect)                          {}
func (e *round3LivingEnt) RemoveEffect(effect.Type)                         {}
func (e *round3LivingEnt) Effects() []effect.Effect                         { return nil }
func (e *round3LivingEnt) Speed() float64                                   { return 0.1 }
func (e *round3LivingEnt) SetSpeed(float64)                                 {}
