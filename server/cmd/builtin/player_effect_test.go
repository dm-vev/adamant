package builtin

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func effectTestCommand() cmd.Command {
	return cmd.New("effect", "", nil, effectCommand{}, clearEffectCommand{})
}

func TestEffectCommandsApplyAndClearLivingTargets(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "EffectTarget", Position: mgl64.Vec3{0, 64, 0}})).(*player.Player)
		zombie := tx.AddEntity(entity.NewZombie(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0}})).(entity.Living)
		if out := runTestCommand(effectTestCommand(), "give @e minecraft:speed 12 2", tx); out.ErrorCount() != 0 {
			t.Fatalf("effect give errors: %v", out.Errors())
		}
		for _, target := range []entity.Living{p, zombie} {
			effects := target.Effects()
			if len(effects) != 1 || effects[0].Level() != 3 || effects[0].Duration() != 12*time.Second {
				t.Fatalf("effects=%v, want speed III for 12s", effects)
			}
		}
		runTestCommand(effectTestCommand(), "give @e minecraft:jump_boost", tx)
		if out := runTestCommand(effectTestCommand(), "clear @e minecraft:speed", tx); out.ErrorCount() != 0 {
			t.Fatalf("effect clear errors: %v", out.Errors())
		}
		if effects := p.Effects(); len(effects) != 1 {
			t.Fatalf("specific clear left %v", effects)
		}
		runTestCommand(effectTestCommand(), "clear @e", tx)
		if len(p.Effects()) != 0 || len(zombie.Effects()) != 0 {
			t.Fatal("clear-all did not clear both targets")
		}
	})
}

func TestEnchantCommandCompatibleAndIncompatibleItems(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "EnchantTarget"})).(*player.Player)
		enchant := cmd.New("enchant", "", nil, enchantCommand{})
		p.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1), item.Stack{})
		if out := runTestCommand(enchant, "@a minecraft:sharpness 3", tx); out.ErrorCount() != 0 {
			t.Fatalf("enchant errors: %v", out.Errors())
		}
		main, off := p.HeldItems()
		if got, ok := main.Enchantment(enchantment.Sharpness); !ok || got.Level() != 3 {
			t.Fatalf("held sharpness=%v present=%v", got, ok)
		}
		if out := runTestCommand(enchant, "@a minecraft:sharpness 9", tx); out.ErrorCount() == 0 {
			t.Fatal("level above Sharpness maximum was accepted")
		}
		p.SetHeldItems(item.NewStack(item.Apple{}, 1), off)
		if out := runTestCommand(enchant, "@a minecraft:sharpness", tx); out.ErrorCount() == 0 {
			t.Fatal("apple unexpectedly accepted Sharpness")
		}
	})
}

// /enchant puts Sweeping Edge, which Bedrock has no ID of, on a sword by its
// Java ID, with the namespace or without, up to its maximum level, and not
// on an axe.
func TestEnchantCommandSweepingEdge(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "SweepTarget"})).(*player.Player)
		enchant := cmd.New("enchant", "", nil, enchantCommand{})
		for _, name := range []string{"minecraft:sweeping_edge", "sweeping_edge"} {
			p.SetHeldItems(item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1), item.Stack{})
			if out := runTestCommand(enchant, "@a "+name+" 3", tx); out.ErrorCount() != 0 {
				t.Fatalf("%s: enchant errors: %v", name, out.Errors())
			}
			main, _ := p.HeldItems()
			if got, ok := main.Enchantment(enchantment.SweepingEdge); !ok || got.Level() != 3 {
				t.Fatalf("%s: held Sweeping Edge=%v present=%v", name, got, ok)
			}
		}
		if out := runTestCommand(enchant, "@a minecraft:sweeping_edge 4", tx); out.ErrorCount() == 0 {
			t.Fatal("level above the Sweeping Edge maximum was accepted")
		}
		p.SetHeldItems(item.NewStack(item.Axe{Tier: item.ToolTierIron}, 1), item.Stack{})
		if out := runTestCommand(enchant, "@a minecraft:sweeping_edge", tx); out.ErrorCount() == 0 {
			t.Fatal("an axe accepted Sweeping Edge")
		}
	})
}

// /enchant ports EnchantCommand: it enchants the main-hand item of each living
// target and prints Java's texts. A lone target that cannot take the
// enchantment fails the command with the reason, several are skipped
// silently, and the command fails with Java's commands.enchant.failed if none took it.
func TestEnchantCommandMessagesForOneTargetAndSeveral(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		add := func(name string) *player.Player {
			return tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: name, Position: mgl64.Vec3{0, 64, 0}})).(*player.Player)
		}
		alice, bob := add("Alice"), add("Bob")
		sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
		zombie := tx.AddEntity(entity.NewZombie(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 0}}))
		cow := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: mgl64.Vec3{4, 64, 0}}))
		reset := func() {
			alice.SetHeldItems(item.Stack{}, item.Stack{})
			bob.SetHeldItems(item.Stack{}, item.Stack{})
			zombie.(interface{ SetHeldItems(a, b item.Stack) }).SetHeldItems(item.Stack{}, item.Stack{})
		}
		enchant := cmd.New("enchant", "", nil, enchantCommand{})
		for _, c := range []struct {
			name, args string
			setup      func()
			message    string
			err        string
		}{
			{name: "single without item", args: "@a[name=Alice] sharpness 3", err: "Alice is not holding any item"},
			{name: "single incompatible", args: "@a[name=Alice] sharpness 3", setup: func() {
				alice.SetHeldItems(item.NewStack(item.Apple{}, 1), item.Stack{})
			}, err: "Apple cannot support that enchantment"},
			{name: "single not living", args: "@e[type=egg] sharpness 3", setup: func() {
				tx.AddEntity(entity.NewEgg(world.EntitySpawnOpts{Position: mgl64.Vec3{6, 64, 0}}, nil))
			}, err: "Egg is not a valid entity for this command"},
			{name: "single mob without item", args: "@e[type=cow] sharpness 3", err: "Cow is not holding any item"},
			{name: "single level too high", args: "@a[name=Alice] sharpness 9", setup: func() {
				alice.SetHeldItems(sword, item.Stack{})
			}, err: "9 is higher than the maximum level of 5 supported by that enchantment"},
			{name: "single enchanted", args: "@a[name=Alice] sharpness 3", setup: func() {
				alice.SetHeldItems(sword, item.Stack{})
			}, message: "Applied enchantment Sharpness III to Alice's item"},
			{name: "single with only level", args: "@a[name=Alice] aqua_affinity", setup: func() {
				alice.SetHeldItems(item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1), item.Stack{})
			}, message: "Applied enchantment Aqua Affinity to Alice's item"},
			{name: "single already has it", args: "@a[name=Alice] sharpness 4", setup: func() {
				alice.SetHeldItems(sword.WithEnchantments(item.NewEnchantment(enchantment.Sharpness, 3)), item.Stack{})
			}, err: "Iron Sword cannot support that enchantment"},
			{name: "single mob enchanted", args: "@e[type=zombie] sharpness 2", setup: func() {
				zombie.(interface{ SetHeldItems(a, b item.Stack) }).SetHeldItems(sword, item.Stack{})
			}, message: "Applied enchantment Sharpness II to Zombie's item"},
			{name: "several enchanted", args: "@a sharpness 3", setup: func() {
				alice.SetHeldItems(sword, item.Stack{})
				bob.SetHeldItems(sword, item.Stack{})
			}, message: "Applied enchantment Sharpness III to 2 entities"},
			{name: "several skip those that cannot", args: "@e sharpness 1", setup: func() {
				alice.SetHeldItems(sword, item.Stack{})
				bob.SetHeldItems(item.NewStack(item.Apple{}, 1), item.Stack{})
			}, message: "Applied enchantment Sharpness I to Alice's item"},
			{name: "several none", args: "@e sharpness 1", err: "Nothing changed. Targets either have no item in their hands or the enchantment could not be applied"},
		} {
			reset()
			if c.setup != nil {
				c.setup()
			}
			out := runTestCommand(enchant, c.args, tx)
			var got string
			switch {
			case out.ErrorCount() > 0:
				got = out.Errors()[0].Error()
			case out.MessageCount() > 0:
				got = out.Messages()[0].String()
			}
			want := c.message + c.err
			if !strings.Contains(got, want) {
				t.Errorf("%s: /enchant %s printed %q, want %q", c.name, c.args, got, want)
			}
		}
		_ = cow
	})
}

// enchantViewer records the main-hand item each mob is shown holding.
type enchantViewer struct {
	world.NopViewer
	mu    sync.Mutex
	shown map[*world.EntityHandle]item.Stack
}

func (v *enchantViewer) ViewEntityItems(e world.Entity) {
	holder, ok := e.(interface {
		HeldItems() (main, off item.Stack)
	})
	if !ok {
		return
	}
	main, _ := holder.HeldItems()
	v.mu.Lock()
	v.shown[e.H()] = main
	v.mu.Unlock()
}

// Mobs that hold an item without a player's hands have a main hand /enchant
// changes, as Mob.setItemSlot lets it in Java, and show viewers the result.
func TestEnchantCommandEnchantsTheItemEveryHoldingMobHolds(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	viewer := &enchantViewer{shown: map[*world.EntityHandle]item.Stack{}}
	loader := world.NewLoader(2, w, viewer)
	t.Cleanup(func() { <-w.Exec(func(tx *world.Tx) { loader.Close(tx) }) })

	type holder interface {
		HeldItems() (main, off item.Stack)
		SetHeldItems(main, off item.Stack)
	}
	for _, c := range []struct {
		name, selector, display string
		spawn                   func(world.EntitySpawnOpts) *world.EntityHandle
	}{
		{"villager", "villager", "Villager", entity.NewVillager},
		{"wandering trader", "wandering_trader", "Wandering Trader", entity.NewWanderingTrader},
		{"fox", "fox", "Fox", entity.NewFox},
		{"panda", "panda", "Panda", entity.NewPanda},
		{"dolphin", "dolphin", "Dolphin", entity.NewDolphin},
		{"copper golem", "copper_golem", "Copper Golem", entity.NewCopperGolem},
		{"zombified piglin", "zombified_piglin", "Zombified Piglin", entity.NewZombifiedPiglin},
		{"piglin", "piglin", "Piglin", entity.NewPiglin},
		{"nautilus", "nautilus", "Nautilus", entity.NewNautilus},
	} {
		t.Run(c.name, func(t *testing.T) {
			<-w.Exec(func(tx *world.Tx) {
				loader.Move(tx, mgl64.Vec3{0, 64, 0})
				loader.Load(tx, 9)
				sword := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1)
				first := tx.AddEntity(c.spawn(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 64, 1}}))
				mob, ok := first.(holder)
				if !ok {
					t.Fatalf("%s has no SetHeldItems", c.name)
				}
				enchant := cmd.New("enchant", "", nil, enchantCommand{})
				run := func(want string) {
					t.Helper()
					out := runTestCommand(enchant, "@e[type="+c.selector+"] sharpness 3", tx)
					var got string
					if out.MessageCount() > 0 {
						got = out.Messages()[0].String()
					} else if out.ErrorCount() > 0 {
						got = out.Errors()[0].Error()
					}
					if got != want {
						t.Fatalf("/enchant printed %q, want %q", got, want)
					}
				}
				check := func(who holder, h *world.EntityHandle) {
					t.Helper()
					main, _ := who.HeldItems()
					if main.Enchantments() == nil || len(main.Enchantments()) != 1 || main.Enchantments()[0].Type() != enchantment.Sharpness || main.Enchantments()[0].Level() != 3 {
						t.Fatalf("held item has enchantments %v, want Sharpness III", main.Enchantments())
					}
					viewer.mu.Lock()
					shown := viewer.shown[h]
					viewer.mu.Unlock()
					if len(shown.Enchantments()) != 1 {
						t.Fatalf("viewers were shown %v, want the enchanted sword", shown.Enchantments())
					}
				}

				mob.SetHeldItems(sword, item.Stack{})
				run("Applied enchantment Sharpness III to " + c.display + "'s item")
				check(mob, first.H())

				second := tx.AddEntity(c.spawn(world.EntitySpawnOpts{Position: mgl64.Vec3{2, 64, 1}}))
				other := second.(holder)
				mob.SetHeldItems(sword, item.Stack{})
				other.SetHeldItems(sword, item.Stack{})
				run("Applied enchantment Sharpness III to 2 entities")
				check(mob, first.H())
				check(other, second.H())
			})
		})
	}
}

func TestEffectGiveInstantEffects(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "InstantTarget", Position: mgl64.Vec3{0, 64, 0}})).(*player.Player)
		before := p.Health()
		if out := runTestCommand(effectTestCommand(), "give @a minecraft:instant_damage 1 0", tx); out.ErrorCount() != 0 {
			t.Fatalf("instant_damage failed: %v", out.Errors())
		}
		if p.Health() >= before {
			t.Fatalf("instant_damage did not hurt player: before=%v after=%v", before, p.Health())
		}
		before = p.Health()
		if out := runTestCommand(effectTestCommand(), "give @a minecraft:instant_health 1 0", tx); out.ErrorCount() != 0 {
			t.Fatalf("instant_health failed: %v", out.Errors())
		}
		if p.Health() <= before {
			t.Fatalf("instant_health did not heal player: before=%v after=%v", before, p.Health())
		}
		if out := runTestCommand(effectTestCommand(), "give @a minecraft:saturation 1 0", tx); out.ErrorCount() != 0 {
			t.Fatalf("saturation failed: %v", out.Errors())
		}
		if out := runTestCommand(effectTestCommand(), "give @a minecraft:instant_health infinite 0", tx); out.ErrorCount() == 0 {
			t.Fatal("instant_health infinite unexpectedly succeeded")
		}
	})
}
