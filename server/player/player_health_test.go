package player

import (
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestNonFiniteHealthInputs(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, client.Nop{}, func(tx *world.Tx, p *Player) {
		p.SetAbsorption(2)
		p.health.AddHealth(-3)
		hp := p.Health()
		for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			p.SetAbsorption(bad)
			if dealt, hurt := p.Hurt(bad, entity.AttackDamageSource{}); hurt || dealt != 0 {
				t.Errorf("Hurt(%v) = (%v, %v)", bad, dealt, hurt)
			}
			if p.Heal(bad, entity.FoodHealingSource{}) != 0 || p.Health() != hp || p.Absorption() != 2 || p.immuneUntilTick != 0 {
				t.Errorf("non-finite input %v changed health, absorption or immunity", bad)
			}
		}
	})
}

func TestHurtZeroDamageAndImmunityExpiry(t *testing.T) {
	w, _ := clientTestWorld(t)
	src := entity.AttackDamageSource{}
	var h *world.EntityHandle
	var expiry int64
	withClientPlayer(t, w, client.Nop{}, func(tx *world.Tx, p *Player) {
		h, expiry = p.H(), tx.CurrentTick()+10
		hp := p.Health()
		// A zero hit is accepted outside immunity. A stronger hit during the
		// window still deals the full difference from zero.
		if dealt, hurt := p.Hurt(0, src); !hurt || dealt != 0 || p.Health() != hp || p.immuneUntilTick != expiry {
			t.Errorf("initial zero hit = (%v, %v), health %v, expiry %d", dealt, hurt, p.Health(), p.immuneUntilTick)
		}
		if dealt, hurt := p.Hurt(0, src); hurt || dealt != 0 || p.lastDamage != 0 || p.immuneUntilTick != expiry {
			t.Errorf("repeated zero hit = (%v, %v), last damage %v, expiry %d", dealt, hurt, p.lastDamage, p.immuneUntilTick)
		}
		if dealt, hurt := p.Hurt(3, src); !hurt || dealt != 3 || p.Health() != hp-3 || p.lastDamage != 3 || p.immuneUntilTick != expiry {
			t.Errorf("stronger hit after zero = (%v, %v), health %v", dealt, hurt, p.Health())
		}
	})
	for range 9 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		e, _ := h.Entity(tx)
		p := e.(*Player)
		hp := p.Health()
		for _, dmg := range []float64{0, 3} {
			if dealt, hurt := p.Hurt(dmg, src); hurt || dealt != 0 {
				t.Errorf("accepted hit of %v on last protected tick", dmg)
			}
		}
		if dealt, hurt := p.Hurt(5, src); !hurt || dealt != 5 || p.Health() != hp-2 || p.lastDamage != 5 || p.immuneUntilTick != expiry {
			t.Errorf("escalating hit left health %v and expiry %d, want %v and %d", p.Health(), p.immuneUntilTick, hp-2, expiry)
		}
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		e, _ := h.Entity(tx)
		p := e.(*Player)
		hp := p.Health()
		if _, hurt := p.Hurt(3, src); !hurt || p.Health() != hp-3 || p.immuneUntilTick != expiry+10 {
			t.Errorf("hit at expiry left health %v and expiry %d, want %v and %d", p.Health(), p.immuneUntilTick, hp-3, expiry+10)
		}
	})
}

type doubleHealHandler struct{ NopHandler }

func (doubleHealHandler) HandleHeal(_ *Context, health *float64, _ world.HealingSource) {
	*health *= 2
}

func TestHealHandlerAndEventListeners(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, client.Nop{}, func(tx *world.Tx, p *Player) {
		p.health.AddHealth(-10)
		src := entity.FoodHealingSource{}
		p.Handle(doubleHealHandler{})
		if got := p.Heal(1, src); got != 2 {
			t.Errorf("handler-only heal = %v, want 2", got)
		}
		p.Handle(nil)
		event.On(tx.Events(), event.PriorityNormal, func(e *HealEvent) { e.Health++ })
		if got := p.Heal(1, src); got != 2 {
			t.Errorf("world-only heal = %v, want 2", got)
		}
		event.On(p.Events(), event.PriorityNormal, func(e *HealEvent) { e.Health *= 3 })
		if got := p.Heal(1, src); got != 4 {
			t.Errorf("player then world heal = %v, want 4", got)
		}
		event.On(p.Events(), event.PriorityHigh, func(e *HealEvent) { e.Cancel() })
		hp := p.Health()
		if got := p.Heal(1, src); got != 0 || p.Health() != hp {
			t.Errorf("cancelled heal = %v, health %v, want 0 and %v", got, p.Health(), hp)
		}
	})
}

// BenchmarkPlayerHealth uses a fixed world tick without viewers or handlers.
// Only the accepted hit needs a fresh immunity window on each iteration.
func BenchmarkPlayerHealth(b *testing.B) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	b.Cleanup(func() { _ = w.Close() })
	for _, name := range []string{"HurtImmune", "Hurt", "Heal"} {
		b.Run(name, func(b *testing.B) {
			<-w.Exec(func(tx *world.Tx) {
				p := tx.AddEntity(world.EntitySpawnOpts{}.New(Type, Config{GameMode: world.GameModeSurvival, Client: client.Nop{}})).(*Player)
				defer p.Close()
				src := entity.AttackDamageSource{}
				b.ReportAllocs()
				switch name {
				case "HurtImmune":
					p.setAttackImmunity(time.Second/2, 2)
					for b.Loop() {
						if _, hurt := p.Hurt(1, src); hurt {
							b.Error("weaker hit bypassed immunity")
							return
						}
					}
				case "Hurt":
					for b.Loop() {
						p.immuneUntilTick = 0
						if _, hurt := p.Hurt(1, src); !hurt {
							b.Error("hit refused outside immunity")
							return
						}
						p.health.AddHealth(1)
					}
				case "Heal":
					for b.Loop() {
						p.health.AddHealth(-1)
						p.Heal(1, entity.FoodHealingSource{})
					}
				}
			})
		})
	}
}

func TestHurtImmunityUsesGameTicks(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		startTick := tx.CurrentTick()
		if dealt, hurt := p.Hurt(5, entity.AttackDamageSource{}); !hurt || dealt != 5 {
			t.Fatalf("first hit = (%v, %v), want (5, true)", dealt, hurt)
		}
		if p.immuneUntilTick != startTick+10 {
			t.Fatalf("immuneUntilTick = %d, want %d", p.immuneUntilTick, startTick+10)
		}
		// Second weaker hit at the same tick is blocked by tick-based i-frames.
		if dealt, hurt := p.Hurt(5, entity.AttackDamageSource{}); hurt || dealt != 0 {
			t.Fatalf("second equal hit on same tick = (%v, %v), want (0, false)", dealt, hurt)
		}
	})
}

func TestEscalatingHitDoesNotResetImmunityTick(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		startTick := tx.CurrentTick()
		if _, hurt := p.Hurt(5, entity.AttackDamageSource{}); !hurt {
			t.Fatal("first hit did not hurt")
		}
		wantUntil := startTick + 10
		if p.immuneUntilTick != wantUntil {
			t.Fatalf("initial immuneUntilTick = %d, want %d", p.immuneUntilTick, wantUntil)
		}
		// Advance 4 ticks and deal an escalating hit.
		tx.World()
		p.immuneUntilTick = startTick + 10
		if _, hurt := p.Hurt(8, entity.AttackDamageSource{}); !hurt {
			t.Fatal("escalating hit did not hurt")
		}
		if p.immuneUntilTick != wantUntil || p.lastDamage != 8 {
			t.Fatalf("escalating hit changed immunity: until=%d (want %d) lastDamage=%v (want 8)", p.immuneUntilTick, wantUntil, p.lastDamage)
		}
	})
}

func TestClearCombatMemoryClearsImmunity(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival})).(*Player)
		p.immuneUntilTick = tx.CurrentTick() + 100000
		p.lastDamage = 99
		p.clearCombatMemory()
		if p.immuneUntilTick != 0 || p.lastDamage != 0 {
			t.Fatalf("clearCombatMemory left immuneUntilTick=%d lastDamage=%v, want 0, 0", p.immuneUntilTick, p.lastDamage)
		}
	})
}

func TestVoidThresholdTotemReturnAndMendNonPositive(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		minY := float64(tx.Range()[0])
		pos := mgl64.Vec3{0.5, minY - 10, 0.5}
		r := clienttest.New()
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: r})).(*Player)
		hp := p.Health()
		p.checkBelowWorld()
		if p.Health() != hp {
			t.Fatalf("player took void damage at minY-10 (%v < %v): health %v -> %v", pos[1], minY, hp, p.Health())
		}
		p.data.Pos[1] = minY - 65
		p.checkBelowWorld()
		if p.Health() >= hp {
			t.Fatalf("player did not take void damage at minY-65")
		}

		// Totem should return (totalDamage, true).
		p.immuneUntilTick = 0
		p.SetHeldItems(item.Stack{}, item.NewStack(item.Totem{}, 1))
		dealt, hurt := p.Hurt(30, entity.AttackDamageSource{})
		if !hurt || dealt != 30 {
			t.Fatalf("totem save returned (%v, %v), want (30, true)", dealt, hurt)
		}

		// mendItems must return early on xp <= 0 without altering item durability.
		damaged := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).
			WithEnchantments(item.NewEnchantment(enchantment.Mending, 1)).
			Damage(50)
		p.SetHeldItems(damaged, item.Stack{})
		if got := p.mendItems(0); got != 0 {
			t.Fatalf("mendItems(0) = %d, want 0", got)
		}
		if got := p.mendItems(-10); got != -10 {
			t.Fatalf("mendItems(-10) = %d, want -10", got)
		}
		if held, _ := p.HeldItems(); held.Durability() != damaged.Durability() {
			t.Fatalf("mendItems(<=0) modified durability: %d -> %d", damaged.Durability(), held.Durability())
		}
	})
}

func TestTickFireReturnsEarlyAfterExtinguish(t *testing.T) {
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
