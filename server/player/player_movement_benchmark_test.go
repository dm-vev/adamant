package player

import (
	"testing"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/player/anticheat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// BenchmarkPlayerGroundMove isolates movement and the anti-cheat checks from
// the rest of Player.Tick and from the cost of recording client calls.
func BenchmarkPlayerGroundMove(b *testing.B) {
	w := tickBenchmarkWorld(b)
	pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
	b.Run("Move", func(b *testing.B) {
		<-w.Exec(func(tx *world.Tx) {
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
				Position: pos, GameMode: world.GameModeSurvival, Client: client.Nop{},
			})).(*Player)
			defer p.Close()
			delta := mgl64.Vec3{0.125, 0, 0}
			b.ReportAllocs()
			for b.Loop() {
				p.Move(delta, 0, 0)
				delta[0] = -delta[0]
			}
			if !p.OnGround() || p.Velocity() == (mgl64.Vec3{}) {
				b.Error("player did not walk on solid ground")
			}
		})
	})
	b.Run("CheckMove", func(b *testing.B) {
		<-w.Exec(func(tx *world.Tx) {
			p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{
				Position: pos, GameMode: world.GameModeSurvival, Client: client.Nop{}, AntiCheat: anticheat.Default(),
			})).(*Player)
			defer p.Close()
			ac := p.anticheat()
			p.onGround = p.groundAt(pos)
			delta := mgl64.Vec3{0.125, 0, 0}
			m := client.Move{Position: pos.Add(delta), ClaimsGround: true}
			if !p.onGround || !p.blocksTrusted(m) || !p.speedJudged(ac, m) || !p.ascendJudged(ac, m) {
				b.Error("expected checked movement on loaded ground")
				return
			}
			b.ReportAllocs()
			for b.Loop() {
				st := p.moveState(ac, delta)
				if p.checkMove(ac, m, delta, st).refused {
					b.Error("ordinary ground movement refused")
					return
				}
				ac.recordMove(m, delta, st, true, true)
			}
		})
	})
}
