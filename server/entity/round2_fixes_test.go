package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestRound2TridentOwnerNBTRoundTrip(t *testing.T) {
	t.Parallel()
	ownerID := uuid.New()
	data := &world.EntityData{Data: tridentConfig{Projectile: tridentConf, Loyalty: 3, Impaling: 5, Channeling: true}.New()}
	b := data.Data.(*tridentBehaviour).ProjectileBehaviour
	b.ownerUUID = ownerID
	b.ownerID, b.ownerIDSet = 42, true

	encoded := entityTridentType.EncodeNBT(data)
	decoded := &world.EntityData{}
	entityTridentType.DecodeNBT(encoded, decoded)
	got := decoded.Data.(*tridentBehaviour).ProjectileBehaviour
	if got.ownerUUID != ownerID {
		t.Fatalf("decoded ownerUUID = %v, want %v", got.ownerUUID, ownerID)
	}
	if !got.ownerIDSet || got.ownerID != 42 {
		t.Fatalf("decoded ownerID = (%d, %v), want (42, true)", got.ownerID, got.ownerIDSet)
	}
}

func TestRound2TridentImpalingCombinedIntoSingleHurt(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Water{Depth: 8, Still: true}, nil)
		cow := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: pos.Vec3Middle()})).(Living)
		trident := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: pos.Vec3Middle(), Velocity: mgl64.Vec3{1, 0, 0}}, nil, item.NewStack(item.Trident{}, 1), 0, 5, false)).(*Ent)
		tb := trident.Behaviour().(*tridentBehaviour)
		before := cow.Health()
		tb.hitEntity(cow, trident, mgl64.Vec3{1, 0, 0}, "", tx)
		dealt := before - cow.Health()
		// Base trident damage is 8 * 1 = 8, Impaling V adds 12.5 -> 20.5 total (clamped by cow max health).
		if dealt <= tridentBaseDamage {
			t.Fatalf("Impaling bonus not combined into single Hurt: dealt %v (base %v)", dealt, tridentBaseDamage)
		}
	})
}

func TestRound2TridentSurvivingBlockHitInvokesHitCallback(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{1, 64, 0}, block.Stone{}, nil)
		owner := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{-4, 64, 0.5}}))
		trident := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64.5, 0.5}, Velocity: mgl64.Vec3{1.0, 0, 0}}, owner, item.NewStack(item.Trident{}, 1), 3, 0, true)).(*Ent)
		tb := trident.Behaviour().(*tridentBehaviour)
		tb.ProjectileBehaviour.Tick(trident, tx)
		if !tb.returning {
			t.Fatal("SurviveBlockCollision returned early without invoking trident hit callback")
		}
	})
}

func TestRound2PoweredWitherBlocksTridentAndBreezeWindCharge(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		wi := tx.AddEntity(NewWither(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*wither)
		wi.state().health.AddHealth(-200)
		if !wi.Powered() {
			t.Fatalf("expected wither to be powered, hp=%v", wi.Health())
		}
		trident := tx.AddEntity(NewTrident(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0.5}}, nil, item.Stack{}, 0, 0, false))
		if _, hurt := wi.Hurt(10, ProjectileDamageSource{Projectile: trident}); hurt {
			t.Fatal("powered wither took damage from minecraft:thrown_trident")
		}
		breeze := tx.AddEntity(NewBreezeWindCharge(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0.5}}, nil))
		if _, hurt := wi.Hurt(10, ProjectileDamageSource{Projectile: breeze}); hurt {
			t.Fatal("powered wither took damage from minecraft:breeze_wind_charge")
		}
	})
}

func TestRound2DeadWitherReloadStaysDead(t *testing.T) {
	t.Parallel()
	data := &world.EntityData{}
	witherConfig{health: 300}.Apply(data)
	s := data.Data.(*witherState)
	s.health.AddHealth(-300)
	s.dead = true
	s.death = 50
	encoded := entityWitherType.EncodeNBT(data)

	reloaded := &world.EntityData{}
	entityWitherType.DecodeNBT(encoded, reloaded)
	rs := reloaded.Data.(*witherState)
	if !rs.dead || rs.death != 50 || rs.health.Health() != 0 {
		t.Fatalf("reloaded dying wither = (dead=%v death=%d hp=%v), want (true, 50, 0)", rs.dead, rs.death, rs.health.Health())
	}
}

func TestRound2WitherBossBarDoesNotResendEveryTick(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		wi := tx.AddEntity(NewWither(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(*wither)
		viewerHandle := world.EntitySpawnOpts{Position: mgl64.Vec3{5.5, 64, 0.5}}.New(fakeBossBarType{}, fakeBossBarConfig{})
		viewer := tx.AddEntity(viewerHandle).(*fakeBossBarViewer)
		wi.updateBossBar()
		if viewer.sent != 1 {
			t.Fatalf("first updateBossBar sent = %d, want 1", viewer.sent)
		}
		wi.updateBossBar()
		if viewer.sent != 1 {
			t.Fatalf("second updateBossBar re-sent bossbar: sent = %d, want 1", viewer.sent)
		}
		// Moving player out of range removes the bossbar.
		viewer.data.Pos = mgl64.Vec3{200, 64, 0.5}
		tx.PlayerMoved()
		wi.updateBossBar()
		if viewer.removed != 1 {
			t.Fatalf("out-of-range updateBossBar removed = %d, want 1", viewer.removed)
		}
	})
}

type fakeBossBarViewer struct {
	*Ent
	sent    int
	removed int
}

type fakeBossBarConfig struct{}

func (fakeBossBarConfig) Apply(*world.EntityData) {}

type fakeBossBarType struct{}

func (fakeBossBarType) EncodeEntity() string        { return "minecraft:player" }
func (fakeBossBarType) BBox(world.Entity) cube.BBox { return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3) }
func (fakeBossBarType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &fakeBossBarViewer{Ent: &Ent{tx: tx, handle: h, data: d}}
}
func (fakeBossBarType) DecodeNBT(map[string]any, *world.EntityData) {}
func (fakeBossBarType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (f *fakeBossBarViewer) SendBossBar(bossbar.BossBar)            { f.sent++ }
func (f *fakeBossBarViewer) RemoveBossBarID(string)                 { f.removed++ }

var _ = fakeBossBarViewer{}

func TestRound2EvokerFangsYCheckWarmupAndTargets(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		fangPos := mgl64.Vec3{0.5, 64, 0.5}
		fang := tx.AddEntity(NewEvokerFangs(world.EntitySpawnOpts{Position: fangPos}, nil, 5)).(*Ent)
		fb := fang.Behaviour().(*evokerFangsBehaviour)
		// During warmup, age must not increment.
		for range 5 {
			fb.Tick(fang, tx)
		}
		if fb.warmup != 0 || fb.age != 0 {
			t.Fatalf("after 5 warmup ticks: warmup=%d age=%d, want 0, 0", fb.warmup, fb.age)
		}
		cowGround := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: fangPos})).(Living)
		cowHigh := tx.AddEntity(NewCow(world.EntitySpawnOpts{Position: fangPos.Add(mgl64.Vec3{0, 200, 0})})).(Living)
		for range 14 {
			fb.Tick(fang, tx)
		}
		if cowGround.Health() >= cowGround.MaxHealth() {
			t.Fatal("evoker fangs did not hurt living entity at ground level")
		}
		if cowHigh.Health() < cowHigh.MaxHealth() {
			t.Fatal("evoker fangs hit entity 200 blocks above")
		}
	})
}

func TestRound2HopperMinecartRespectsHopperExtractable(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		above := cube.Pos{0, 2, 0}
		f := block.NewFurnace(cube.North)
		inv := f.Inventory(tx, above)
		_ = inv.SetItem(0, item.NewStack(item.RawIron{}, 4)) // input slot: must NOT be extracted
		_ = inv.SetItem(1, item.NewStack(item.Coal{}, 4))    // fuel slot: must NOT be extracted
		tx.SetBlock(above, f, nil)

		b := hopperMinecartConf.New()
		if b.pull(above, tx) {
			t.Fatalf("hopper minecart extracted ore/fuel from furnace: %v", b.inv.Items())
		}
		// Result slot MUST be extractable.
		_ = inv.SetItem(2, item.NewStack(item.IronIngot{}, 2))
		if !b.pull(above, tx) {
			t.Fatal("hopper minecart did not extract smelted result from furnace")
		}
		got, _ := b.inv.Item(0)
		if got.Count() != 1 {
			t.Fatalf("extracted count = %d, want 1", got.Count())
		}
		// Second pull must stack onto slot 0 (Count() change check).
		if !b.pull(above, tx) {
			t.Fatal("hopper minecart did not extract second smelted result")
		}
		got, _ = b.inv.Item(0)
		if got.Count() != 2 {
			t.Fatalf("stacked extracted count = %d, want 2", got.Count())
		}
	})
}

func TestRound2DragonDeflectsBreezeWindCharge(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		data := world.EntityData{Pos: mgl64.Vec3{0, 64, 0}, Data: enderDragonBehaviourConfig{Phase: dragonSittingFlaming}.New()}
		dragon := &enderDragon{Ent: &Ent{tx: tx, data: &data}}
		breeze := tx.AddEntity(NewBreezeWindCharge(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}, nil))
		if dealt, hurt := dragon.HurtPart("head", 10, ProjectileDamageSource{Projectile: breeze}); hurt || dealt != 0 {
			t.Fatalf("sitting dragon took damage from minecraft:breeze_wind_charge: dealt=%v hurt=%v", dealt, hurt)
		}
	})
}

func TestRound2NonPiercingArrowDoesNotFreezeInDragonGap(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		dragon := tx.AddEntity(NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}})).(*enderDragon)
		// Fly through the grown outer BBox gap above the dragon body while missing every sub-part.
		start := mgl64.Vec3{-1, 67.8, 0}
		vel := mgl64.Vec3{2, 0, 0}
		if _, _, hit := dragon.PartHitFrom(start, vel, vel.Len()); hit {
			t.Fatalf("test ray unexpectedly hit a dragon sub-part: parts=%+v", dragon.PartBoxes())
		}
		arrow := tx.AddEntity(NewArrow(world.EntitySpawnOpts{Position: start, Velocity: vel}, nil)).(*Ent)
		arrow.Behaviour().(*ProjectileBehaviour).Tick(arrow, tx)
		if arrow.Velocity().Len() == 0 {
			t.Fatal("non-piercing arrow froze mid-air in Ender Dragon BBox gap")
		}
	})
}
