package menu_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

var (
	upgradeTemplate = item.NewStack(item.SmithingTemplate{Template: item.TemplateNetheriteUpgrade()}, 1)
	coastTemplate   = item.NewStack(item.SmithingTemplate{Template: item.TemplateCoast()}, 1)
	netheriteSword  = recipe.NewSmithingTransform(item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1),
		item.NewStack(item.NetheriteIngot{}, 1), upgradeTemplate, item.NewStack(item.Sword{Tier: item.ToolTierNetherite}, 1), "smithing_table")
	coastTrim = recipe.NewSmithingTrim(recipe.NewItemTag("minecraft:trimmable_armors", 1),
		recipe.NewItemTag("minecraft:trim_materials", 1), coastTemplate, "smithing_table")
)

// TestSmith upgrades a diamond sword to netherite and trims a chestplate
// with the coast trim of iron: one of each input is taken, and the result
// is one item.
func TestSmith(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		r                         recipe.Recipe
		input, material, template item.Stack
		check                     func(t *testing.T, res item.Stack)
	}{
		{
			name: "a netherite upgrade", r: netheriteSword,
			input:    item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1),
			material: item.NewStack(item.NetheriteIngot{}, 3), template: upgradeTemplate.Grow(1),
			check: func(t *testing.T, res item.Stack) {
				if s, ok := res.Item().(item.Sword); !ok || s.Tier != item.ToolTierNetherite {
					t.Errorf("the result is %v, want a netherite sword", res)
				}
			},
		},
		{
			name: "a coast trim of iron", r: coastTrim,
			input:    item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1),
			material: item.NewStack(item.IronIngot{}, 3), template: coastTemplate.Grow(1),
			check: func(t *testing.T, res item.Stack) {
				c, ok := res.Item().(item.Chestplate)
				if !ok || c.Trim.Template != item.TemplateCoast() || c.Trim.Material != (item.IronIngot{}) {
					t.Errorf("the result is %v, want a chestplate of the coast trim of iron", res)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := newWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				b, inv := stationBatch(t, tx, cube.Pos{}, block.SmithingTable{}, &stationOwner{}, map[int]item.Stack{
					menu.UISmithingInput: tc.input, menu.UISmithingMaterial: tc.material, menu.UISmithingTemplate: tc.template,
				})
				if err := b.Smith(tc.r); err != nil {
					t.Fatal(err)
				}
				if uiSlot(inv, menu.UISmithingInput).Count() != 0 || uiSlot(inv, menu.UISmithingMaterial).Count() != 2 || uiSlot(inv, menu.UISmithingTemplate).Count() != 1 {
					t.Error("not one of each input was taken")
				}
				res := uiSlot(inv, menu.UIResult)
				if res.Count() != 1 {
					t.Fatalf("the result is %v, want one item", res)
				}
				tc.check(t, res)
				want := []menu.Name{
					roleName(menu.RoleSmithingInput, menu.UISmithingInput),
					roleName(menu.RoleSmithingMaterial, menu.UISmithingMaterial),
					roleName(menu.RoleSmithingTemplate, menu.UISmithingTemplate),
					roleName(menu.RoleResult, menu.UIResult),
				}
				if got := names(b); !slices.Equal(got, want) {
					t.Errorf("changes named %v, want %v", got, want)
				}
			})
		})
	}
}

// TestSmithWithASlotEmpty checks a smithing craft with the input, the
// material or the template empty, or several of them: it is refused with
// a menu.MissingInputError of the input or the material, the first empty,
// else of the template, and changes nothing. A recipe of a stack of
// variants, as the game registers the netherite upgrades of armour, or of
// tags, as it registers trims, panicked in matchingStacks for an empty
// slot. BDS 1.26.52.3 refuses such a craft with 38 (MissingInputItem) for
// an empty input or material, whatever else is empty, and with 35 for the
// template alone.
func TestSmithWithASlotEmpty(t *testing.T) {
	chestplate := recipe.NewSmithingTransform(item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1).WithValue("variants", true),
		item.NewStack(item.NetheriteIngot{}, 1), upgradeTemplate, item.NewStack(item.Chestplate{Tier: item.ArmourTierNetherite{}}, 1), "smithing_table")
	for _, r := range []struct {
		name                      string
		r                         recipe.Recipe
		input, material, template item.Stack
	}{
		{"a netherite sword", netheriteSword, item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1), item.NewStack(item.NetheriteIngot{}, 1), upgradeTemplate},
		{"a netherite chestplate, of variants", chestplate, item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1), item.NewStack(item.NetheriteIngot{}, 1), upgradeTemplate},
		{"a coast trim, of tags", coastTrim, item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1), item.NewStack(item.IronIngot{}, 1), coastTemplate},
	} {
		for empty := 1; empty < 8; empty++ {
			input, material, template := r.input, r.material, r.template
			want := menu.RoleSmithingTemplate
			if empty&4 != 0 {
				template = item.Stack{}
			}
			if empty&2 != 0 {
				material, want = item.Stack{}, menu.RoleSmithingMaterial
			}
			if empty&1 != 0 {
				input, want = item.Stack{}, menu.RoleSmithingInput
			}
			t.Run(fmt.Sprintf("%s, empty %03b", r.name, empty), func(t *testing.T) {
				w, _ := newWorld(t)
				<-w.Exec(func(tx *world.Tx) {
					b, _ := stationBatch(t, tx, cube.Pos{}, block.SmithingTable{}, &stationOwner{}, map[int]item.Stack{
						menu.UISmithingInput: input, menu.UISmithingMaterial: material, menu.UISmithingTemplate: template,
					})
					var err error
					func() {
						defer func() {
							if p := recover(); p != nil {
								t.Fatalf("Smith panicked: %v", p)
							}
						}()
						err = b.Smith(r.r)
					}()
					var missing menu.MissingInputError
					if !errors.As(err, &missing) || missing.Role != want {
						t.Errorf("Smith: %v, want a MissingInputError of role %d", err, want)
					}
					if len(b.Changes()) != 0 {
						t.Errorf("the refusal changed %d slots", len(b.Changes()))
					}
				})
			})
		}
	}
}

// TestSmithRefused checks the requests of a smithing table refused before
// anything changes.
func TestSmithRefused(t *testing.T) {
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)
	ingot := item.NewStack(item.NetheriteIngot{}, 1)
	for _, tc := range []struct {
		name                      string
		b                         world.Block
		r                         recipe.Recipe
		input, material, template item.Stack
	}{
		{"no smithing table", block.Stone{}, netheriteSword, sword, ingot, upgradeTemplate},
		{"a recipe of the crafting table", block.SmithingTable{}, recipe.NewShapeless([]recipe.Item{sword}, sword, "crafting_table"), sword, ingot, upgradeTemplate},
		{"a shapeless recipe of the smithing table", block.SmithingTable{}, recipe.NewShapeless([]recipe.Item{sword}, sword, "smithing_table"), sword, ingot, upgradeTemplate},
		{"an iron sword", block.SmithingTable{}, netheriteSword, item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1), ingot, upgradeTemplate},
		{"a locked sword", block.SmithingTable{}, netheriteSword, sword.WithLockMode(item.LockInSlot), ingot, upgradeTemplate},
		{"an iron ingot", block.SmithingTable{}, netheriteSword, sword, item.NewStack(item.IronIngot{}, 1), upgradeTemplate},
		{"a locked ingot", block.SmithingTable{}, netheriteSword, sword, ingot.WithLockMode(item.LockInInventory), upgradeTemplate},
		{"the coast template", block.SmithingTable{}, netheriteSword, sword, ingot, coastTemplate},
		{"a locked template", block.SmithingTable{}, netheriteSword, sword, ingot, upgradeTemplate.WithLockMode(item.LockInSlot)},
		{"a sword trimmed", block.SmithingTable{}, coastTrim, sword, item.NewStack(item.IronIngot{}, 1), coastTemplate},
		{"a trim of a stick", block.SmithingTable{}, coastTrim, item.NewStack(item.Chestplate{Tier: item.ArmourTierIron{}}, 1), item.NewStack(item.Stick{}, 1), coastTemplate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := newWorld(t)
			<-w.Exec(func(tx *world.Tx) {
				b, _ := stationBatch(t, tx, cube.Pos{}, tc.b, &stationOwner{}, map[int]item.Stack{
					menu.UISmithingInput: tc.input, menu.UISmithingMaterial: tc.material, menu.UISmithingTemplate: tc.template,
				})
				if err := b.Smith(tc.r); err == nil {
					t.Fatal("the recipe was not refused")
				}
				if len(b.Changes()) != 0 {
					t.Errorf("the refusal changed %d slots", len(b.Changes()))
				}
			})
		})
	}
	t.Run("no menu", func(t *testing.T) {
		w, _ := newWorld(t)
		<-w.Exec(func(tx *world.Tx) {
			b := menu.Begin(menu.Opts{Tx: tx, Owner: &stationOwner{}, Name: testName})
			if err := b.Smith(netheriteSword); err == nil {
				t.Fatal("a recipe with no menu open was not refused")
			}
		})
	})
}

type smithSoundViewer struct {
	world.NopViewer
	sounds []world.Sound
}

func (v *smithSoundViewer) ViewSound(_ mgl64.Vec3, s world.Sound) {
	v.sounds = append(v.sounds, s)
}

func TestSmithSoundOnCommitAndRollback(t *testing.T) {
	hasSmithSound := func(sounds []world.Sound) bool {
		for _, s := range sounds {
			if c, ok := s.(sound.Custom); ok && c.Name == "block.smithing_table.use" && c.Volume == 1 && c.Pitch == 1 {
				return true
			}
		}
		return false
	}

	for _, commit := range []bool{true, false} {
		name := "rollback"
		if commit {
			name = "commit"
		}
		t.Run(name, func(t *testing.T) {
			w, _ := newWorld(t)
			viewer := &smithSoundViewer{}
			loader := world.NewLoader(1, w, viewer)
			t.Cleanup(func() {
				<-w.Exec(func(tx *world.Tx) { loader.Close(tx) })
			})

			<-w.Exec(func(tx *world.Tx) {
				loader.Move(tx, mgl64.Vec3{})
				loader.Load(tx, 9)
			})
			<-w.Exec(func(tx *world.Tx) {
				b, _ := stationBatch(t, tx, cube.Pos{}, block.SmithingTable{}, &stationOwner{}, map[int]item.Stack{
					menu.UISmithingInput:    item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1),
					menu.UISmithingMaterial: item.NewStack(item.NetheriteIngot{}, 1),
					menu.UISmithingTemplate: upgradeTemplate,
				})
				if err := b.Smith(netheriteSword); err != nil {
					t.Fatal(err)
				}
				if hasSmithSound(viewer.sounds) {
					t.Fatal("smithing sound played before Commit")
				}
				if commit {
					b.Commit()
				} else {
					b.Rollback()
				}
			})

			if got := hasSmithSound(viewer.sounds); got != commit {
				t.Fatalf("commit=%v smithing sound played=%v, want %v (sounds=%#v)", commit, got, commit, viewer.sounds)
			}
		})
	}
}

func TestSmithValidatesBeforeConsuming(t *testing.T) {
	w, _ := newWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		badTemplate := item.NewStack(item.Stick{}, 1)
		badTrim := recipe.NewSmithingTrim(
			recipe.NewItemTag("minecraft:trimmable_armors", 1),
			recipe.NewItemTag("minecraft:trim_materials", 1),
			badTemplate,
			"smithing_table",
		)
		b, inv := stationBatch(t, tx, cube.Pos{}, block.SmithingTable{}, &stationOwner{}, map[int]item.Stack{
			menu.UISmithingInput:    item.NewStack(item.Chestplate{Tier: item.ArmourTierDiamond{}}, 1),
			menu.UISmithingMaterial: item.NewStack(item.IronIngot{}, 1),
			menu.UISmithingTemplate: badTemplate,
		})
		if err := b.Smith(badTrim); err == nil {
			t.Fatal("expected smithing trim with non-template to fail")
		}
		if len(b.Changes()) != 0 {
			t.Fatalf("failed Smith made %d slot changes, want 0", len(b.Changes()))
		}
		if uiSlot(inv, menu.UISmithingInput).Empty() || uiSlot(inv, menu.UISmithingMaterial).Empty() || uiSlot(inv, menu.UISmithingTemplate).Empty() {
			t.Fatal("failed Smith consumed input slots")
		}
	})
}
