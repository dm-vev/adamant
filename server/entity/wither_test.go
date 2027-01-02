package entity

import (
	"testing"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestPoweredWitherBlocksTridentAndBreezeWindCharge(t *testing.T) {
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

func TestDeadWitherReloadStaysDead(t *testing.T) {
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

func TestWitherBossBarDoesNotResendEveryTick(t *testing.T) {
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

type fakeBossBarConfig = emptyEntityConfig

type fakeBossBarType struct{ testPlayerType }

func (fakeBossBarType) Open(tx *world.Tx, h *world.EntityHandle, d *world.EntityData) world.Entity {
	return &fakeBossBarViewer{Ent: &Ent{tx: tx, handle: h, data: d}}
}

func (f *fakeBossBarViewer) SendBossBar(bossbar.BossBar) { f.sent++ }
func (f *fakeBossBarViewer) RemoveBossBarID(string)      { f.removed++ }
