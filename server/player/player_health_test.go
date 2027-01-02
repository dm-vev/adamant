package player

import (
	"math"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/world"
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
