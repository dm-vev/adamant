package player

import (
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func BenchmarkCooldownActive(b *testing.B) {
	const name = "minecraft:ender_pearl"
	for _, kind := range []string{"empty", "miss", "hit"} {
		b.Run(kind, func(b *testing.B) {
			s := cooldownState{cooldowns: make(map[string]time.Time)}
			switch kind {
			case "hit":
				s.cooldownSet(name, time.Hour)
			case "miss":
				s.cooldownSet("minecraft:shield", time.Hour)
			}
			now := time.Now()
			b.ReportAllocs()
			for b.Loop() {
				s.cooldownActive(name, now)
			}
		})
	}
}

// BenchmarkPlayerItemActions uses a real transaction with no listeners, viewers or client.
func BenchmarkPlayerItemActions(b *testing.B) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
	apple := item.NewStack(item.Apple{}, 1)
	run := func(name string, f func(*testing.B, *Player)) {
		b.Run(name, func(b *testing.B) {
			<-w.Exec(func(tx *world.Tx) {
				p := tx.AddEntity(world.EntitySpawnOpts{}.New(Type, Config{})).(*Player)
				defer p.Close()
				b.ReportAllocs()
				f(b, p)
			})
		})
	}
	run("dispatchItemUse", func(b *testing.B, p *Player) {
		for b.Loop() {
			p.dispatchItemUseEvent(apple)
		}
	})
	run("dispatchItemPickup", func(b *testing.B, p *Player) {
		for b.Loop() {
			s := apple
			p.dispatchItemPickupEvent(&s)
		}
	})
	run("dispatchHeldSlotChange", func(b *testing.B, p *Player) {
		for b.Loop() {
			p.dispatchHeldSlotChangeEvent(0, 1)
		}
	})
	run("HasCooldown/empty", func(b *testing.B, p *Player) {
		it := sword.Item()
		for b.Loop() {
			p.HasCooldown(it)
		}
	})
	run("UseItem/empty", func(b *testing.B, p *Player) {
		for b.Loop() {
			p.UseItem()
		}
	})
	run("UseItem/sword", func(b *testing.B, p *Player) {
		p.SetHeldItems(sword, item.Stack{})
		for b.Loop() {
			p.UseItem()
		}
	})
	run("UseItem/cooldown", func(b *testing.B, p *Player) {
		p.SetHeldItems(item.NewStack(item.EnderPearl{}, 1), item.Stack{})
		p.SetCooldown(item.EnderPearl{}, time.Hour)
		for b.Loop() {
			p.UseItem()
		}
	})
	run("SetHeldSlot/same", func(b *testing.B, p *Player) {
		for b.Loop() {
			_ = p.SetHeldSlot(0)
		}
	})
	run("SetHeldSlot/switch", func(b *testing.B, p *Player) {
		slot := 0
		for b.Loop() {
			slot ^= 1
			_ = p.SetHeldSlot(slot)
		}
	})
}
