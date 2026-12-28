package builtin

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestKillCommandKillsMobAndPlayer(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		mob := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}})).(entity.Living)
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "KillTarget", GameMode: world.GameModeSurvival})).(*player.Player)
		if out := runTestCommand(newKillCommand(), "@e", tx); out.ErrorCount() != 0 {
			t.Fatalf("kill errors: %v", out.Errors())
		}
		if !mob.Dead() || !p.Dead() {
			t.Fatalf("kill left entities alive: mob=%v player=%v", mob.Health(), p.Health())
		}
	})
}

func TestKillCommandKillsDroppedItemsOnly(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		mob := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}})).(entity.Living)
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "SafePlayer", GameMode: world.GameModeSurvival})).(*player.Player)
		drop := tx.AddEntity(entity.NewItem(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 1}}, item.NewStack(block.Stone{}, 1)))
		dropHandle := drop.H()

		out := runTestCommand(newKillCommand(), "@e[type=item]", tx)
		if out.ErrorCount() != 0 {
			t.Fatalf("kill @e[type=item] errors: %v", out.Errors())
		}
		if out.Result() != 1 {
			t.Fatalf("kill @e[type=item] result = %d, want 1", out.Result())
		}
		if !dropHandle.Closed() {
			t.Fatal("dropped item entity was not closed by /kill @e[type=item]")
		}
		if mob.Dead() || p.Dead() {
			t.Fatalf("kill @e[type=item] harmed living entities: mobDead=%v playerDead=%v", mob.Dead(), p.Dead())
		}
	})
}

func TestDamageCommandAppliesTypedDamage(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}})).(entity.Living)
		before := target.Health()
		if out := runTestCommand(newDamageCommand(), "@e 3 fall", tx); out.ErrorCount() != 0 {
			t.Fatalf("damage errors: %v", out.Errors())
		}
		if got := before - target.Health(); got != 3 {
			t.Fatalf("fall damage dealt %v, want 3", got)
		}
		if out := runTestCommand(newDamageCommand(), "@e 1 not_a_damage_type", tx); out.ErrorCount() == 0 {
			t.Fatal("unknown damage type was accepted")
		}
	})
}

func firstTranslationKey(t text.Text) (string, bool) {
	if key, _, ok := t.Translation(); ok {
		return key, true
	}
	for c := range t.Children() {
		if key, ok := firstTranslationKey(c); ok {
			return key, true
		}
	}
	return "", false
}

func TestDamageCommandDeathMessages(t *testing.T) {
	cases := []struct {
		damageType string
		wantKey    string
	}{
		{"fall", "death.attack.fall"},
		{"lava", "death.attack.lava"},
		{"hot_floor", "death.attack.magma"},
		{"starve", "death.attack.starve"},
		{"cactus", "death.attack.cactus"},
		{"sweet_berry_bush", "death.attack.sweetBerry"},
		{"stalagmite", "death.attack.stalagmite"},
		{"drown", "death.attack.drown"},
		{"in_wall", "death.attack.inWall"},
		{"out_of_world", "death.attack.outOfWorld"},
		{"lightning_bolt", "death.attack.lightningBolt"},
		{"magic", "death.attack.magic"},
		{"wither", "death.attack.wither"},
		{"explosion", "death.attack.explosion"},
		{"in_fire", "death.attack.inFire"},
		{"on_fire", "death.attack.onFire"},
		{"fire", "death.attack.onFire"},
		{"fireball", "death.attack.fireball"},
		{"freeze", "death.attack.freeze"},
		{"falling_anvil", "death.attack.anvil"},
		{"falling_stalactite", "death.attack.stalactite"},
		{"falling_block", "death.attack.fallingBlock"},
		{"fly_into_wall", "death.attack.flyIntoWall"},
		{"bad_respawn_point", "death.attack.badRespawnPoint.message"},
		{"generic_kill", "death.attack.genericKill"},
	}
	for _, tc := range cases {
		t.Run(tc.damageType, func(t *testing.T) {
			w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
			t.Cleanup(func() { _ = w.Close() })
			playersAtLevel(t, 4)
			rec := clienttest.New()
			<-w.Exec(func(tx *world.Tx) {
				p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{
					Name:     "Victim",
					GameMode: world.GameModeSurvival,
					Client:   rec,
				})).(*player.Player)
				rec.Reset()
				runTestCommand(newDamageCommand(), "@a[name=Victim] 100 "+tc.damageType, tx)
				if !p.Dead() {
					t.Fatalf("player survived /damage @a[name=Victim] 100 %s (hp=%v)", tc.damageType, p.Health())
				}
			})
			calls := rec.CallsTo("SendMessage")
			if len(calls) == 0 {
				t.Fatalf("no death message sent for %s", tc.damageType)
			}
			msg, ok := calls[0].Args[0].(text.Text)
			if !ok {
				t.Fatalf("SendMessage arg is %T, want text.Text", calls[0].Args[0])
			}
			gotKey, ok := firstTranslationKey(msg)
			if !ok || gotKey != tc.wantKey {
				t.Fatalf("damage %s: death message key = %q (ok=%v), want %q (msg=%q)", tc.damageType, gotKey, ok, tc.wantKey, msg.String())
			}
		})
	}
}

func TestDamageCommandExplosionByPlayerDeathMessage(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	playersAtLevel(t, 4)
	rec := clienttest.New()
	<-w.Exec(func(tx *world.Tx) {
		killer := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{
			Name:     "Bomber",
			GameMode: world.GameModeSurvival,
		})).(*player.Player)
		victim := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{
			Name:     "Victim",
			GameMode: world.GameModeSurvival,
			Client:   rec,
		})).(*player.Player)
		rec.Reset()
		runTestCommand(newDamageCommand(), "@a[name=Victim] 100 explosion by Bomber", tx)
		if !victim.Dead() {
			t.Fatalf("victim survived explosion damage by %s", killer.Name())
		}
	})
	calls := rec.CallsTo("SendMessage")
	if len(calls) == 0 {
		t.Fatal("no death message sent for explosion by player")
	}
	msg := calls[0].Args[0].(text.Text)
	gotKey, ok := firstTranslationKey(msg)
	if !ok || gotKey != "death.attack.explosion.player" {
		t.Fatalf("explosion by player: death message key = %q, want %q", gotKey, "death.attack.explosion.player")
	}
}

func TestDamageAndKillCommandEnderDragon(t *testing.T) {
	damageTypes := []string{"generic", "fall", "magic", "out_of_world", "generic_kill"}
	for _, dt := range damageTypes {
		t.Run("damage_"+dt, func(t *testing.T) {
			w := world.Config{Dim: world.End, Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
			t.Cleanup(func() { _ = w.Close() })
			<-w.Exec(func(tx *world.Tx) {
				dragon := tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 100, 0}})).(entity.Living)
				before := dragon.Health()
				out := runTestCommand(newDamageCommand(), "@e[type=ender_dragon] 50 "+dt, tx)
				if out.ErrorCount() != 0 {
					t.Fatalf("damage ender_dragon %s errors: %v", dt, out.Errors())
				}
				if out.Result() != 1 {
					t.Fatalf("damage ender_dragon %s result = %d, want 1", dt, out.Result())
				}
				if got := before - dragon.Health(); got != 50 {
					t.Fatalf("damage ender_dragon %s dealt %v, want 50 (before=%v after=%v)", dt, got, before, dragon.Health())
				}
			})
		})
	}
	t.Run("kill", func(t *testing.T) {
		w := world.Config{Dim: world.End, Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		<-w.Exec(func(tx *world.Tx) {
			dragon := tx.AddEntity(entity.NewEnderDragon(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 100, 0}})).(entity.Living)
			out := runTestCommand(newKillCommand(), "@e[type=ender_dragon]", tx)
			if out.ErrorCount() != 0 {
				t.Fatalf("kill ender_dragon errors: %v", out.Errors())
			}
			// NewEnderDragon starts in dragonHovering (isSitting == true), so a
			// killing blow drops its health straight to 0 (Dead == true).
			if !dragon.Dead() || dragon.Health() != 0 {
				t.Fatalf("kill ender_dragon left health=%v dead=%v, want 0 and dead", dragon.Health(), dragon.Dead())
			}
		})
	})
}

func TestDamageCommandSpecialMobsAndCrystal(t *testing.T) {
	t.Run("wither_invulnerable_generic_kill", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		<-w.Exec(func(tx *world.Tx) {
			for _, pos := range []cube.Pos{{0, 64, 0}, {0, 65, 0}, {-1, 65, 0}, {1, 65, 0}} {
				tx.SetBlock(pos, block.SoulSand{}, nil)
			}
			for x := -1; x <= 1; x++ {
				tx.SetBlock(cube.Pos{x, 66, 0}, block.Skull{Type: block.WitherSkeletonSkull()}, nil)
			}
			if !tx.World().EntityRegistry().Config().WitherPattern(tx, cube.Pos{0, 66, 0}) {
				t.Fatal("failed to summon wither")
			}
			var wi entity.Living
			for e := range tx.Entities() {
				if e.H().Type().EncodeEntity() == "minecraft:wither" {
					wi = e.(entity.Living)
					break
				}
			}
			if wi == nil {
				t.Fatal("summoned wither not found")
			}
			before := wi.Health()
			if out := runTestCommand(newDamageCommand(), "@e[type=wither] 20 generic_kill", tx); out.ErrorCount() != 0 {
				t.Fatalf("damage wither generic_kill errors: %v", out.Errors())
			}
			if got := before - wi.Health(); got != 20 {
				t.Fatalf("wither generic_kill dealt %v, want 20", got)
			}
		})
	})
	t.Run("shulker_closed_magic", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		<-w.Exec(func(tx *world.Tx) {
			shulker := tx.AddEntity(entity.NewShulker(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, entity.ShulkerBehaviourConfig{})).(entity.Living)
			before := shulker.Health()
			if out := runTestCommand(newDamageCommand(), "@e[type=shulker] 10 magic", tx); out.ErrorCount() != 0 {
				t.Fatalf("damage shulker magic errors: %v", out.Errors())
			}
			if got := before - shulker.Health(); got != 10 {
				t.Fatalf("closed shulker magic dealt %v, want 10 (no shell armor reduction)", got)
			}
		})
	})
	t.Run("end_crystal_destroy", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		<-w.Exec(func(tx *world.Tx) {
			crystal := tx.AddEntity(entity.NewEndCrystal(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}}, entity.EndCrystalBehaviourConfig{}))
			handle := crystal.H()
			out := runTestCommand(newDamageCommand(), "@e[type=end_crystal] 1", tx)
			if out.ErrorCount() != 0 {
				t.Fatalf("damage end_crystal errors: %v", out.Errors())
			}
			if out.Result() != 1 {
				t.Fatalf("damage end_crystal result = %d, want 1", out.Result())
			}
			if !handle.Closed() {
				t.Fatal("end crystal was not destroyed by /damage")
			}
		})
	})
	t.Run("cow", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		<-w.Exec(func(tx *world.Tx) {
			cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 64, 0.5}})).(entity.Living)
			before := cow.Health()
			out := runTestCommand(newDamageCommand(), "@e[type=cow] 4 generic", tx)
			if out.ErrorCount() != 0 {
				t.Fatalf("damage cow errors: %v", out.Errors())
			}
			if got := before - cow.Health(); got != 4 {
				t.Fatalf("cow generic damage dealt %v, want 4", got)
			}
		})
	})
	t.Run("creative_player_generic_kill", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		<-w.Exec(func(tx *world.Tx) {
			p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "CreativeVictim", GameMode: world.GameModeCreative})).(*player.Player)
			out := runTestCommand(newDamageCommand(), "@a[name=CreativeVictim] 100 generic_kill", tx)
			if out.ErrorCount() != 0 {
				t.Fatalf("damage creative player generic_kill errors: %v", out.Errors())
			}
			if !p.Dead() {
				t.Fatalf("creative player survived generic_kill (hp=%v)", p.Health())
			}
		})
	})
	t.Run("spectator_player_kill", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
		t.Cleanup(func() { _ = w.Close() })
		<-w.Exec(func(tx *world.Tx) {
			p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "SpectatorVictim", GameMode: world.GameModeSpectator})).(*player.Player)
			out := runTestCommand(newKillCommand(), "@a[name=SpectatorVictim]", tx)
			if out.ErrorCount() != 0 {
				t.Fatalf("kill spectator player errors: %v", out.Errors())
			}
			if !p.Dead() {
				t.Fatalf("spectator player survived /kill (hp=%v)", p.Health())
			}
		})
	})
}
