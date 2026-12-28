package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestGameTypeFromMode(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		mode world.GameMode
		want int32
	}{
		"survival":  {world.GameModeSurvival, mc.GameTypeSurvival},
		"creative":  {world.GameModeCreative, mc.GameTypeCreative},
		"spectator": {world.GameModeSpectator, mc.GameTypeSpectator},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := GameTypeFromMode(test.mode); got != test.want {
				t.Fatalf("game type = %d, want %d", got, test.want)
			}
		})
	}
}

func TestResyncInventory(t *testing.T) {
	t.Parallel()
	s := &Session{
		br:          world.DefaultBlockRegistry,
		inv:         inventory.New(36, nil),
		offHand:     inventory.New(1, nil),
		holdPackets: 1,
	}
	s.ResyncInventory()

	for _, want := range []uint32{mc.WindowIDInventory, mc.WindowIDOffHand} {
		pk := s.testPacket()
		content, ok := pk.(*mc.InventoryContentPacket)
		if !ok {
			t.Fatalf("packet type = %T, want *mc.InventoryContentPacket", pk)
		}
		if content.WindowID != want {
			t.Errorf("window ID = %v, want %v", content.WindowID, want)
		}
	}
}

func TestSendGameModeResendsAbilitiesAfterDelay(t *testing.T) {
	s, c, w := abilityTestSession(t, 10*time.Millisecond)
	var task *world.Task
	if err := w.Do(func(*world.Tx) {
		s.SendGameMode(c)
		task = abilityResendTask(s)
	}).Wait(context.Background()); err != nil {
		t.Fatalf("send game mode: %v", err)
	}

	pk := s.testPacket()
	gameType, ok := pk.(*mc.SetPlayerGameTypePacket)
	if !ok {
		t.Fatalf("packet type = %T, want *mc.SetPlayerGameTypePacket", pk)
	}
	if gameType.GameType != mc.GameTypeCreative {
		t.Fatalf("game type = %d, want %d", gameType.GameType, mc.GameTypeCreative)
	}
	if pk := s.testPacket(); pk != nil {
		t.Fatalf("ability packet sent without delay: %T", pk)
	}
	if err := task.Wait(context.Background()); err != nil {
		t.Fatalf("resend abilities: %v", err)
	}

	pk = s.testPacket()
	abilities, ok := pk.(*mc.UpdateAbilitiesPacket)
	if !ok {
		t.Fatalf("packet type = %T, want *mc.UpdateAbilitiesPacket", pk)
	}
	want := uint32(mc.AbilityMayFly | mc.AbilityInvulnerable | mc.AbilityInstantBuild | mc.AbilityBuild | mc.AbilityMine | mc.AbilityDoorsAndSwitches | mc.AbilityOpenContainers | mc.AbilityAttackPlayers | mc.AbilityAttackMobs)
	if got := abilities.AbilityData.Layers[0].Values; got != want {
		t.Fatalf("ability values = %b, want %b", got, want)
	}
}

func TestCloseConnectionCancelsDelayedAbilityResend(t *testing.T) {
	t.Parallel()
	s, c, w := abilityTestSession(t, time.Hour)
	var task *world.Task
	if err := w.Do(func(*world.Tx) {
		s.SendGameMode(c)
		task = abilityResendTask(s)
	}).Wait(context.Background()); err != nil {
		t.Fatalf("send game mode: %v", err)
	}
	s.testPacket() // SetPlayerGameType.

	s.CloseConnection()
	s.abilityResendMu.Lock()
	resend := s.abilityResend
	s.abilityResendMu.Unlock()
	if resend != nil {
		t.Fatal("closed session retained delayed ability task")
	}
	if err := task.Wait(context.Background()); !errors.Is(err, world.ErrTaskCancelled) {
		t.Fatalf("delayed ability resend error = %v, want %v", err, world.ErrTaskCancelled)
	}
	if pk := s.testPacket(); pk != nil {
		t.Fatalf("ability packet sent after close: %T", pk)
	}
}

func TestNewAbilityResendCancelsStaleTask(t *testing.T) {
	t.Parallel()
	s, c, w := abilityTestSession(t, time.Hour)
	var first, second *world.Task
	if err := w.Do(func(*world.Tx) {
		s.SendGameMode(c)
		first = abilityResendTask(s)
		s.SendGameMode(c)
		second = abilityResendTask(s)
	}).Wait(context.Background()); err != nil {
		t.Fatalf("send game modes: %v", err)
	}
	if first == second {
		t.Fatal("replacement reused stale ability task")
	}
	if err := first.Wait(context.Background()); !errors.Is(err, world.ErrTaskCancelled) {
		t.Fatalf("stale ability resend error = %v, want %v", err, world.ErrTaskCancelled)
	}
}

func TestSpectatorAbilityResendDoesNotDeadlockStartFlying(t *testing.T) {
	s, c, w := abilityTestSession(t, time.Millisecond)
	c.mode = world.GameModeSpectator
	c.session = s
	c.startedFlying = make(chan struct{})

	var task *world.Task
	if err := w.Do(func(*world.Tx) {
		s.SendGameMode(c)
		task = abilityResendTask(s)
	}).Wait(context.Background()); err != nil {
		t.Fatalf("send game mode: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := task.Wait(ctx); err != nil {
		t.Fatalf("spectator ability resend: %v", err)
	}
	select {
	case <-c.startedFlying:
	case <-ctx.Done():
		t.Fatal("StartFlying re-entry deadlocked delayed ability resend")
	}
}

func abilityResendTask(s *Session) *world.Task {
	s.abilityResendMu.Lock()
	defer s.abilityResendMu.Unlock()
	return s.abilityResend
}

func abilityTestSession(t *testing.T, delay time.Duration) (*Session, *abilityTestControllable, *world.World) {
	t.Helper()
	s := &Session{
		conn:               abilityTestConn{},
		holdPackets:        1,
		abilityResendDelay: delay,
	}
	c := &abilityTestControllable{mode: world.GameModeCreative}
	c.handle = world.EntitySpawnOpts{}.New(abilityTestType{c: c}, abilityTestConfig{})
	s.ent = c.handle
	s.entityRuntimeIDs = map[*world.EntityHandle]uint64{c.handle: selfEntityRuntimeID}
	s.entities = map[uint64]*world.EntityHandle{selfEntityRuntimeID: c.handle}
	w := world.Config{Synchronous: true}.New()
	if err := w.Do(func(tx *world.Tx) { tx.AddEntity(c.handle) }).Wait(context.Background()); err != nil {
		t.Fatalf("add controllable: %v", err)
	}
	t.Cleanup(func() {
		s.CloseConnection()
		_ = w.Close()
	})
	return s, c, w
}

type abilityTestControllable struct {
	Controllable
	handle        *world.EntityHandle
	mode          world.GameMode
	session       *Session
	startedFlying chan struct{}
	startFlying   sync.Once
}

func (c *abilityTestControllable) Close() error               { return nil }
func (c *abilityTestControllable) H() *world.EntityHandle     { return c.handle }
func (c *abilityTestControllable) Position() mgl64.Vec3       { return mgl64.Vec3{} }
func (c *abilityTestControllable) Rotation() cube.Rotation    { return cube.Rotation{} }
func (c *abilityTestControllable) GameMode() world.GameMode   { return c.mode }
func (*abilityTestControllable) Flying() bool                 { return false }
func (*abilityTestControllable) FlightSpeed() float64         { return 0.05 }
func (*abilityTestControllable) VerticalFlightSpeed() float64 { return 0.05 }
func (c *abilityTestControllable) StartFlying() {
	c.startFlying.Do(func() {
		c.session.SendGameMode(c)
		close(c.startedFlying)
	})
}

type abilityTestType struct{ c *abilityTestControllable }

func (t abilityTestType) Open(*world.Tx, *world.EntityHandle, *world.EntityData) world.Entity {
	return t.c
}
func (abilityTestType) EncodeEntity() string                        { return "test:abilities" }
func (abilityTestType) BBox(world.Entity) cube.BBox                 { return cube.BBox{} }
func (abilityTestType) DecodeNBT(map[string]any, *world.EntityData) {}
func (abilityTestType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type abilityTestConfig struct{}

func (abilityTestConfig) Apply(*world.EntityData) {}

type abilityTestConn struct{ Conn }

func (abilityTestConn) Close() error { return nil }

func TestSendRecipesExposesSpecialRecipes(t *testing.T) {
	id := uuid.MustParse("442d85ed-8272-4543-a6f1-418f90ded05d")
	stick, apple := item.NewStack(item.Stick{}, 1), item.NewStack(item.Apple{}, 1)
	recipe.Register(recipe.NewShaped([]recipe.Item{stick}, apple, recipe.Shape{1, 1}, "crafting_table"))
	recipe.Register(recipe.NewUserDataShapeless([]recipe.Item{stick}, apple, "crafting_table"))
	recipe.Register(recipe.NewMulti(id))

	s := &Session{
		br:          world.DefaultBlockRegistry,
		recipes:     make(map[uint32]recipe.Recipe),
		holdPackets: 1,
	}
	s.sendRecipes()
	raw := s.testPacket()
	if st, ok := raw.(*staticPacket); ok {
		raw = st.Packet
	}
	pk, ok := raw.(*mc.CraftingDataPacket)
	if !ok {
		t.Fatalf("packet type = %T, want *mc.CraftingDataPacket", raw)
	}
	if len(pk.ShapedRecipes) == 0 || !pk.ShapedRecipes[len(pk.ShapedRecipes)-1].AssumeSymmetry {
		t.Fatal("shaped recipe is not visible through symmetry metadata")
	}
	if len(pk.UserDataShapelessRecipes) == 0 {
		t.Fatal("user-data shapeless recipe missing from CraftingData")
	}
	if len(pk.MultiRecipes) == 0 || pk.MultiRecipes[len(pk.MultiRecipes)-1].UUID != id {
		t.Fatalf("multi recipes = %#v, want UUID %s", pk.MultiRecipes, id)
	}
}

func TestCraftingAcceptsUserDataShapelessRecipes(t *testing.T) {
	t.Parallel()
	s := craftingTestSession()
	s.recipes[1] = recipe.NewUserDataShapeless(nil, item.Stack{}, "crafting_table")
	const want = "times crafted must be at least 1"
	if err := handleCraftingRequest(t, nil, craftingTestHandler(), s, mc.ItemStackRequest{RequestID: -1, Actions: []mc.StackRequestAction{
		&mc.CraftRecipeStackRequestAction{RecipeNetworkID: 1},
	}}); err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Fatalf("normal craft error = %v, want %q", err, want)
	}
	if err := handleCraftingRequest(t, nil, craftingTestHandler(), s, mc.ItemStackRequest{RequestID: -3, Actions: []mc.StackRequestAction{
		&mc.AutoCraftRecipeStackRequestAction{RecipeNetworkID: 1},
	}}); err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Fatalf("auto craft error = %v, want %q", err, want)
	}
}

func TestMultiRecipeCraftsServerValidatedResult(t *testing.T) {
	t.Parallel()
	s := craftingTestSession()
	first := item.NewStack(item.Bow{}, 1).WithDurability(10)
	second := item.NewStack(item.Bow{}, 1).WithDurability(20)
	_ = s.ui.SetItem(menu.UICraftingSmall, first)
	_ = s.ui.SetItem(menu.UICraftingSmall+1, second)
	s.recipes[1] = recipe.NewMulti(uuid.MustParse("00000000-0000-0000-0000-000000000001"))

	h := craftingTestHandler()
	expected := item.NewStack(item.Bow{}, 1).WithDurability(49)
	err := handleCraftingRequest(t, nil, h, s, mc.ItemStackRequest{RequestID: -1, Actions: []mc.StackRequestAction{
		&mc.CraftRecipeStackRequestAction{RecipeNetworkID: 1, NumberOfCrafts: 1},
		&mc.CraftResultsDeprecatedStackRequestAction{TimesCrafted: 1, ResultItems: []mc.StackRequestItem{multiResultItem(expected)}},
		&mc.ConsumeStackRequestAction{Count: 1, Source: craftingSlot(menu.UICraftingSmall, item_id(first))},
		&mc.ConsumeStackRequestAction{Count: 1, Source: craftingSlot(menu.UICraftingSmall+1, item_id(second))},
	}})
	if err != nil {
		t.Fatal(err)
	}
	result, _ := s.ui.Item(menu.UIResult)
	if _, ok := result.Item().(item.Bow); !ok || result.Durability() != 49 {
		t.Fatalf("multi repair result = %v, want bow with 49 durability", result)
	}
	for _, slot := range []int{menu.UICraftingSmall, menu.UICraftingSmall + 1} {
		if input, _ := s.ui.Item(slot); !input.Empty() {
			t.Fatalf("multi recipe input slot %d was not consumed", slot)
		}
	}
}

func TestUserDataShapelessPreservesServerSourceNBT(t *testing.T) {
	t.Parallel()
	s := craftingTestSession()
	sourceBox := block.NewShulkerBox()
	sourceBox.Type = block.RedShulkerBox()
	_ = sourceBox.Inventory(nil, cube.Pos{}).SetItem(0, item.NewStack(item.Apple{}, 3))
	source := item.NewStack(sourceBox, 1).WithCustomName("Supplies")
	dye := item.NewStack(item.Dye{Colour: item.ColourBlue()}, 1)
	_ = s.ui.SetItem(menu.UICraftingSmall, source)
	_ = s.ui.SetItem(menu.UICraftingSmall+1, dye)

	expectedBox := block.NewShulkerBox()
	expectedBox.Type = block.RedShulkerBox()
	outputBox := block.NewShulkerBox()
	outputBox.Type = block.BlueShulkerBox()
	s.recipes[1] = recipe.NewUserDataShapeless([]recipe.Item{item.NewStack(expectedBox, 1), dye}, item.NewStack(outputBox, 1), "crafting_table")

	h := craftingTestHandler()
	err := handleCraftingRequest(t, nil, h, s, mc.ItemStackRequest{RequestID: -1, Actions: []mc.StackRequestAction{
		&mc.CraftRecipeStackRequestAction{RecipeNetworkID: 1, NumberOfCrafts: 1},
		&mc.CraftResultsDeprecatedStackRequestAction{TimesCrafted: 1, ResultItems: []mc.StackRequestItem{{
			Identifier: "minecraft:blue_shulker_box",
			Count:      1,
			NBTData:    map[string]any{"CustomName": "injected"},
		}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	result, _ := s.ui.Item(menu.UIResult)
	box, ok := result.Item().(block.ShulkerBox)
	if !ok {
		t.Fatalf("result item = %T, want block.ShulkerBox", result.Item())
	}
	if name, _ := box.EncodeItem(); name != "minecraft:blue_shulker_box" {
		t.Fatalf("result item = %s, want blue shulker box", name)
	}
	contents, _ := box.Inventory(nil, cube.Pos{}).Item(0)
	if contents.Count() != 3 || result.CustomName() != "Supplies" {
		t.Fatalf("preserved result = %v with contents %v", result, contents)
	}
}

func TestMultiRecipeRejectsUntrustedConsumption(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		id       string
		result   mc.StackRequestItem
		input    []item.Stack
		consumes []int
	}{
		{
			name:     "unrelated payment",
			id:       repairMultiRecipe,
			result:   mc.StackRequestItem{Identifier: "minecraft:bow", Count: 1},
			input:    []item.Stack{item.NewStack(item.Bow{}, 1), item.NewStack(item.Bow{}, 1), item.NewStack(item.Apple{}, 1)},
			consumes: []int{2},
		},
		{
			name:     "one of two repair inputs",
			id:       repairMultiRecipe,
			result:   mc.StackRequestItem{Identifier: "minecraft:bow", Count: 1},
			input:    []item.Stack{item.NewStack(item.Bow{}, 1), item.NewStack(item.Bow{}, 1)},
			consumes: []int{0},
		},
		{
			name:     "retained valuable source",
			id:       repairMultiRecipe,
			result:   mc.StackRequestItem{Identifier: "minecraft:bow", Count: 1},
			input:    []item.Stack{item.NewStack(item.Bow{}, 1).WithCustomName("valuable"), item.NewStack(item.Bow{}, 1), item.NewStack(item.Apple{}, 1)},
			consumes: []int{1, 2},
		},
		{
			name:     "duplicate slot",
			id:       repairMultiRecipe,
			result:   mc.StackRequestItem{Identifier: "minecraft:bow", Count: 1},
			input:    []item.Stack{item.NewStack(item.Bow{}, 1), item.NewStack(item.Bow{}, 1)},
			consumes: []int{0, 0},
		},
		{
			name:     "arbitrary grid item",
			id:       repairMultiRecipe,
			result:   mc.StackRequestItem{Identifier: "minecraft:bow", Count: 1},
			input:    []item.Stack{item.NewStack(item.Bow{}, 1), item.NewStack(item.Bow{}, 1), item.NewStack(item.Apple{}, 1)},
			consumes: []int{0, 1, 2},
		},
		{
			name:     "excessive output count",
			id:       repairMultiRecipe,
			result:   mc.StackRequestItem{Identifier: "minecraft:bow", Count: 2},
			input:    []item.Stack{item.NewStack(item.Bow{}, 1), item.NewStack(item.Bow{}, 1)},
			consumes: []int{0, 1},
		},
		{
			name:     "unrestricted UUID output",
			id:       "00000000-0000-0000-0000-0000000000c8",
			result:   mc.StackRequestItem{Identifier: "minecraft:diamond", Count: 64},
			input:    []item.Stack{item.NewStack(item.Apple{}, 1)},
			consumes: []int{0},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := craftingTestSession()
			for slot, stack := range test.input {
				_ = s.ui.SetItem(menu.UICraftingSmall+slot, stack)
			}
			err := handleCraftingRequest(t, nil, craftingTestHandler(), s, multiCraftingRequest(s, test.id, test.result, test.consumes...))
			requireRejectedCraft(t, s, err, test.input)
		})
	}
	t.Run("excessive consumed count", func(t *testing.T) {
		s := craftingTestSession()
		input := []item.Stack{item.NewStack(item.Paper{}, 2), item.NewStack(item.Gunpowder{}, 1)}
		for slot, stack := range input {
			_ = s.ui.SetItem(menu.UICraftingSmall+slot, stack)
		}
		req := multiCraftingRequest(s, fireworkMultiRecipe, mc.StackRequestItem{Identifier: "minecraft:firework_rocket", Count: 3}, 0, 1)
		req.Actions[2].(*mc.ConsumeStackRequestAction).Count = 2
		err := handleCraftingRequest(t, nil, craftingTestHandler(), s, req)
		requireRejectedCraft(t, s, err, input)
	})
}

func TestUserDataShapelessRejectsExtraGridItem(t *testing.T) {
	t.Parallel()
	s := craftingTestSession()
	box := block.NewShulkerBox()
	box.Type = block.RedShulkerBox()
	input := []item.Stack{
		item.NewStack(box, 1).WithCustomName("valuable"),
		item.NewStack(item.Dye{Colour: item.ColourBlue()}, 1),
		item.NewStack(item.Apple{}, 1),
	}
	for slot, stack := range input {
		_ = s.ui.SetItem(menu.UICraftingSmall+slot, stack)
	}
	output := block.NewShulkerBox()
	output.Type = block.BlueShulkerBox()
	s.recipes[1] = recipe.NewUserDataShapeless([]recipe.Item{item.NewStack(box, 1), input[1]}, item.NewStack(output, 1), "crafting_table")

	err := handleCraftingRequest(t, nil, craftingTestHandler(), s, mc.ItemStackRequest{RequestID: -1, Actions: []mc.StackRequestAction{
		&mc.CraftRecipeStackRequestAction{RecipeNetworkID: 1, NumberOfCrafts: 1},
	}})
	requireRejectedCraft(t, s, err, input)
}

func TestMultiRecipeValidRepresentatives(t *testing.T) {
	t.Parallel()
	t.Run("firework", func(t *testing.T) {
		s := craftingTestSession()
		input := []item.Stack{
			item.NewStack(item.Paper{}, 1),
			item.NewStack(item.Gunpowder{}, 1),
			item.NewStack(item.FireworkStar{}, 1),
		}
		expected := item.NewStack(item.Firework{Duration: time.Second, Explosions: []item.FireworkExplosion{{}}}, 3)
		result := craftValidMulti(t, s, fireworkMultiRecipe, multiResultItem(expected), input)
		firework, ok := result.Item().(item.Firework)
		if !ok || result.Count() != 3 || firework.Duration != time.Second || len(firework.Explosions) != 1 {
			t.Fatalf("firework result = %#v x%d", result.Item(), result.Count())
		}
	})
	t.Run("map clone", func(t *testing.T) {
		s := craftingTestSession()
		input := []item.Stack{
			item.NewStack(craftingNamedItem("minecraft:filled_map"), 1).WithCustomName("trusted map"),
			item.NewStack(craftingNamedItem("minecraft:empty_map"), 1),
		}
		expected := input[0].Grow(1)
		result := craftValidMulti(t, s, mapCloningCartographyMultiRecipe, multiResultItem(expected), input)
		if result.Count() != 2 || result.CustomName() != "trusted map" {
			t.Fatalf("map clone result = %v", result)
		}
	})
	t.Run("book clone", func(t *testing.T) {
		s := craftingTestSession()
		input := []item.Stack{
			item.NewStack(item.WrittenBook{Title: "Trusted", Author: "Server", Pages: []string{"page"}, Generation: item.OriginalGeneration()}, 1),
			item.NewStack(item.BookAndQuill{}, 1),
		}
		expected := item.NewStack(item.WrittenBook{Title: "Trusted", Author: "Server", Pages: []string{"page"}, Generation: item.CopyGeneration()}, 2)
		result := craftValidMulti(t, s, bookCloningMultiRecipe, multiResultItem(expected), input)
		book, ok := result.Item().(item.WrittenBook)
		if !ok || result.Count() != 2 || book.Title != "Trusted" || book.Generation.Uint8() != 1 {
			t.Fatalf("book clone result = %#v x%d", result.Item(), result.Count())
		}
	})
	t.Run("banner duplicate", func(t *testing.T) {
		s := craftingTestSession()
		patterned := block.Banner{Colour: item.ColourRed(), Patterns: []block.BannerPatternLayer{{Type: block.BorderBannerPattern(), Colour: item.ColourBlack()}}}
		input := []item.Stack{item.NewStack(patterned, 1), item.NewStack(block.Banner{Colour: item.ColourRed()}, 1)}
		result := craftValidMulti(t, s, bannerDuplicateMultiRecipe, multiResultItem(input[0].Grow(1)), input)
		banner, ok := result.Item().(block.Banner)
		if !ok || result.Count() != 2 || len(banner.Patterns) != 1 {
			t.Fatalf("banner duplicate result = %#v x%d", result.Item(), result.Count())
		}
	})
	t.Run("banner add pattern", func(t *testing.T) {
		s := craftingTestSession()
		base := block.Banner{Colour: item.ColourWhite()}
		input := []item.Stack{
			item.NewStack(base, 1),
			item.NewStack(item.Dye{Colour: item.ColourRed()}, 1),
			item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1),
		}
		output := base
		output.Patterns = []block.BannerPatternLayer{{Type: block.CreeperBannerPattern(), Colour: item.ColourRed()}}
		_, meta := base.EncodeItem()
		result := craftValidMulti(t, s, bannerAddPatternMultiRecipe, mc.StackRequestItem{
			Identifier:    "minecraft:banner",
			MetadataValue: uint32(meta),
			Count:         1,
			NBTData:       output.EncodeNBT(),
		}, input)
		banner, ok := result.Item().(block.Banner)
		if !ok || len(banner.Patterns) != 1 || banner.Patterns[0].Type != block.CreeperBannerPattern() {
			t.Fatalf("banner pattern result = %#v", result.Item())
		}
	})
}

func TestBannerMultiRecipeDerivesPatternFromGrid(t *testing.T) {
	t.Parallel()
	t.Run("border arrangement", func(t *testing.T) {
		s := largeCraftingTestSession(t)
		base := block.Banner{Colour: item.ColourWhite()}
		input := make([]item.Stack, 9)
		for slot := range input {
			input[slot] = item.NewStack(item.Dye{Colour: item.ColourRed()}, 1)
		}
		input[4] = item.NewStack(base, 1)
		expected := base
		expected.Patterns = []block.BannerPatternLayer{{Type: block.BorderBannerPattern(), Colour: item.ColourRed()}}
		result := craftValidMulti(t, s, bannerAddPatternMultiRecipe, multiResultItem(item.NewStack(expected, 1)), input)
		banner := result.Item().(block.Banner)
		if len(banner.Patterns) != 1 || banner.Patterns[0].Type != block.BorderBannerPattern() {
			t.Fatalf("banner result = %#v, want border", banner)
		}
	})

	t.Run("template pattern", func(t *testing.T) {
		s := craftingTestSession()
		base := block.Banner{Colour: item.ColourWhite()}
		input := []item.Stack{
			item.NewStack(base, 1),
			item.NewStack(item.Dye{Colour: item.ColourRed()}, 1),
			item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1),
		}
		expected := base
		expected.Patterns = []block.BannerPatternLayer{{Type: block.CreeperBannerPattern(), Colour: item.ColourRed()}}
		craftValidMulti(t, s, bannerAddPatternMultiRecipe, multiResultItem(item.NewStack(expected, 1)), input)
	})
}

func TestBannerMultiRecipeRejectsForgedPatterns(t *testing.T) {
	t.Parallel()
	base := block.Banner{Colour: item.ColourWhite()}
	red := item.NewStack(item.Dye{Colour: item.ColourRed()}, 1)
	patterned := func(pattern block.BannerPatternType) item.Stack {
		output := base
		output.Patterns = []block.BannerPatternLayer{{Type: pattern, Colour: item.ColourRed()}}
		return item.NewStack(output, 1)
	}
	tests := []struct {
		name   string
		large  bool
		input  []item.Stack
		result mc.StackRequestItem
	}{
		{
			name:   "illager source",
			input:  []item.Stack{item.NewStack(block.Banner{Colour: item.ColourWhite(), Illager: true}, 1), red, item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1)},
			result: multiResultItem(patterned(block.CreeperBannerPattern())),
		},
		{
			name:   "forged illager result",
			input:  []item.Stack{item.NewStack(base, 1), red, item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1)},
			result: multiResultItem(item.NewStack(block.Banner{Colour: item.ColourWhite(), Illager: true, Patterns: []block.BannerPatternLayer{{Type: block.CreeperBannerPattern(), Colour: item.ColourRed()}}}, 1)),
		},
		{
			name:   "mojang without template",
			input:  []item.Stack{item.NewStack(base, 1), red},
			result: multiResultItem(patterned(block.MojangBannerPattern())),
		},
		{
			name:   "creeper without template",
			input:  []item.Stack{item.NewStack(base, 1), red},
			result: multiResultItem(patterned(block.CreeperBannerPattern())),
		},
		{
			name:   "wrong template",
			input:  []item.Stack{item.NewStack(base, 1), red, item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1)},
			result: multiResultItem(patterned(block.SkullBannerPattern())),
		},
		{
			name:  "invalid arrangement",
			large: true,
			input: []item.Stack{
				item.NewStack(base, 1), red, red,
				{}, {}, {},
				{}, {}, {},
			},
			result: multiResultItem(patterned(block.StripeTopBannerPattern())),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := craftingTestSession()
			if test.large {
				openCraftingTable(t, s)
			}
			setCraftingInput(t, s, test.input)
			err := handleCraftingRequest(t, nil, craftingTestHandler(), s, multiCraftingRequest(s, bannerAddPatternMultiRecipe, test.result, nonEmptySlots(test.input)...))
			requireRejectedCraft(t, s, err, test.input)
		})
	}

	t.Run("arbitrary result NBT", func(t *testing.T) {
		s := craftingTestSession()
		input := []item.Stack{item.NewStack(base, 1), red, item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1)}
		setCraftingInput(t, s, input)
		result := multiResultItem(patterned(block.CreeperBannerPattern()))
		result.NBTData["forged"] = int32(1)
		err := handleCraftingRequest(t, nil, craftingTestHandler(), s, multiCraftingRequest(s, bannerAddPatternMultiRecipe, result, 0, 1, 2))
		requireRejectedCraft(t, s, err, input)
	})

	t.Run("invalid duplicate order", func(t *testing.T) {
		s := craftingTestSession()
		patternedBanner := base
		patternedBanner.Patterns = []block.BannerPatternLayer{{Type: block.BorderBannerPattern(), Colour: item.ColourRed()}}
		input := []item.Stack{item.NewStack(base, 1), item.NewStack(patternedBanner, 1)}
		setCraftingInput(t, s, input)
		err := handleCraftingRequest(t, nil, craftingTestHandler(), s, multiCraftingRequest(s, bannerDuplicateMultiRecipe, multiResultItem(input[1].Grow(1)), 0, 1))
		requireRejectedCraft(t, s, err, input)
	})
}

func TestMapMultiRecipesApplyStateTransitions(t *testing.T) {
	t.Parallel()
	base := world.MapData{
		ID: 42, Dimension: 0, CenterX: 64, CenterZ: 64, Scale: 2, Tracking: true,
		Colors: make([]byte, 128*128),
	}
	base.Colors[17] = 7

	t.Run("extend crafting creates a coarser independent map", func(t *testing.T) {
		input := make([]item.Stack, 9)
		for slot := range input {
			input[slot] = item.NewStack(item.Paper{}, 1)
		}
		input[4] = craftingMapStack()
		data := base
		data.Scale = 1
		w, provider := mapCraftingWorld(t, data)
		result := craftMapValidMulti(t, w, craftingTestSession(), mapExtendingMultiRecipe, craftingMapStack(), input)
		requireMapTransition(t, result, 43)
		got, err := w.MapData(43)
		if err != nil || got.Scale != 2 || got.ParentID != 42 || got.Colors[17] != 0 {
			t.Fatalf("scaled map = %#v, err %v; want new blank scale-2 child", got, err)
		}
		source, err := provider.LoadMap(42)
		if err != nil || source.Scale != 1 || source.Colors[17] != 7 {
			t.Fatalf("source map changed during scaling: %#v, err %v", source, err)
		}
	})

	t.Run("extend cartography creates a coarser independent map", func(t *testing.T) {
		data := base
		data.Scale = 1
		w, _ := mapCraftingWorld(t, data)
		result := craftMapValidMulti(t, w, craftingTestSession(), mapExtendingCartographyMultiRecipe, craftingMapStack(),
			[]item.Stack{craftingMapStack(), item.NewStack(item.Paper{}, 1)})
		requireMapTransition(t, result, 43)
		got, err := w.MapData(43)
		if err != nil || got.Scale != 2 || got.ParentID != 42 {
			t.Fatalf("scaled map = %#v, err %v; want scale 2 child of map 42", got, err)
		}
	})

	t.Run("lock cartography creates an independent locked copy", func(t *testing.T) {
		w, provider := mapCraftingWorld(t, base)
		result := craftMapValidMulti(t, w, craftingTestSession(), mapLockingMultiRecipe, craftingMapStack(),
			[]item.Stack{craftingMapStack(), item.NewStack(craftingNamedItem("minecraft:glass_pane"), 1)})
		requireMapTransition(t, result, 43)
		got, err := w.MapData(43)
		source, sourceErr := provider.LoadMap(42)
		if err != nil || sourceErr != nil || !got.Locked || got.ParentID != 42 || got.Colors[17] != 7 ||
			source.Locked || source.Colors[17] != 7 {
			t.Fatalf("locked map = %#v (err %v), source = %#v (err %v)", got, err, source, sourceErr)
		}
	})

	t.Run("clone crafting preserves saved map identity", func(t *testing.T) {
		input := []item.Stack{craftingMapStack(), item.NewStack(craftingNamedItem("minecraft:empty_map"), 1), item.NewStack(craftingNamedItem("minecraft:empty_map"), 1)}
		expected := craftingMapStack().Grow(2)
		result := craftValidMulti(t, craftingTestSession(), mapCloningMultiRecipe, multiResultItem(expected), input)
		if !result.Equal(expected) {
			t.Fatalf("map clone result = %v, want %v", result, expected)
		}
	})

	t.Run("clone cartography preserves saved map identity", func(t *testing.T) {
		input := []item.Stack{craftingMapStack(), item.NewStack(craftingNamedItem("minecraft:empty_map"), 1)}
		expected := craftingMapStack().Grow(1)
		result := craftValidMulti(t, craftingTestSession(), mapCloningCartographyMultiRecipe, multiResultItem(expected), input)
		if !result.Equal(expected) {
			t.Fatalf("map clone result = %v, want %v", result, expected)
		}
	})
}

func TestMapMultiRecipesRejectImpossibleTransitions(t *testing.T) {
	t.Parallel()
	t.Run("extend locked map", func(t *testing.T) {
		data := world.MapData{ID: 42, Scale: 1, Locked: true, Colors: make([]byte, 128*128)}
		w, _ := mapCraftingWorld(t, data)
		s := craftingTestSession()
		openCartographyTable(t, w, s)
		input := []item.Stack{craftingMapStack(), item.NewStack(item.Paper{}, 1)}
		setCraftingInput(t, s, input)
		craftErr := handleCraftingRequest(t, w, craftingTestHandler(), s, multiCraftingRequest(s, mapExtendingCartographyMultiRecipe, multiResultItem(input[0]), 0, 1))
		requireRejectedCraft(t, s, craftErr, input)
	})

	t.Run("extend maximum scale", func(t *testing.T) {
		data := world.MapData{ID: 42, Scale: 4, Colors: make([]byte, 128*128)}
		w, _ := mapCraftingWorld(t, data)
		s := craftingTestSession()
		openCartographyTable(t, w, s)
		input := []item.Stack{craftingMapStack(), item.NewStack(item.Paper{}, 1)}
		setCraftingInput(t, s, input)
		craftErr := handleCraftingRequest(t, w, craftingTestHandler(), s, multiCraftingRequest(s, mapExtendingCartographyMultiRecipe, multiResultItem(input[0]), 0, 1))
		requireRejectedCraft(t, s, craftErr, input)
	})

	t.Run("lock already locked map", func(t *testing.T) {
		data := world.MapData{ID: 42, Scale: 1, Locked: true, Colors: make([]byte, 128*128)}
		w, _ := mapCraftingWorld(t, data)
		s := craftingTestSession()
		openCartographyTable(t, w, s)
		input := []item.Stack{craftingMapStack(), item.NewStack(craftingNamedItem("minecraft:glass_pane"), 1)}
		setCraftingInput(t, s, input)
		craftErr := handleCraftingRequest(t, w, craftingTestHandler(), s, multiCraftingRequest(s, mapLockingMultiRecipe, multiResultItem(input[0]), 0, 1))
		requireRejectedCraft(t, s, craftErr, input)
	})

	t.Run("forged scale result does not create a map", func(t *testing.T) {
		data := world.MapData{ID: 42, Scale: 1, Colors: make([]byte, 128*128)}
		w, _ := mapCraftingWorld(t, data)
		s := craftingTestSession()
		openCartographyTable(t, w, s)
		input := []item.Stack{craftingMapStack(), item.NewStack(item.Paper{}, 1)}
		setCraftingInput(t, s, input)
		forged := craftingMapStack().WithCustomName("forged")
		craftErr := handleCraftingRequest(t, w, craftingTestHandler(), s, multiCraftingRequest(s, mapExtendingCartographyMultiRecipe, multiResultItem(forged), 0, 1))
		requireRejectedCraft(t, s, craftErr, input)
		if _, err := w.MapData(43); err == nil {
			t.Fatal("rejected map craft made a new map")
		}
	})

	t.Run("map without saved state", func(t *testing.T) {
		w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
		s := craftingTestSession()
		openCartographyTable(t, w, s)
		input := []item.Stack{item.NewStack(item.FilledMap{}, 1), item.NewStack(item.Paper{}, 1)}
		setCraftingInput(t, s, input)
		err := handleCraftingRequest(t, w, craftingTestHandler(), s, multiCraftingRequest(s, mapExtendingCartographyMultiRecipe, multiResultItem(input[0]), 0, 1))
		requireRejectedCraft(t, s, err, input)
	})
}

func mapCraftingWorld(t *testing.T, source world.MapData) (*world.World, *mapCraftingProvider) {
	t.Helper()
	provider := newMapCraftingProvider()
	provider.maps[source.ID] = source
	provider.nextID = source.ID
	w := (world.Config{Provider: provider, Synchronous: true}).New()
	t.Cleanup(func() { _ = w.Close() })
	return w, provider
}

func craftMapValidMulti(t *testing.T, w *world.World, s *Session, id string, expected item.Stack, input []item.Stack) item.Stack {
	t.Helper()
	if isCartographyRecipe(id) {
		openCartographyTable(t, w, s)
	} else if len(input) == 9 {
		openCraftingTable(t, s)
	}
	setCraftingInput(t, s, input)
	craftErr := handleCraftingRequest(t, w, craftingTestHandler(), s, multiCraftingRequest(s, id, multiResultItem(expected), nonEmptySlots(input)...))
	if craftErr != nil {
		t.Fatal(craftErr)
	}
	crafted, _ := s.ui.Item(menu.UIResult)
	return crafted
}

func requireMapTransition(t *testing.T, result item.Stack, id int64) {
	t.Helper()
	mapItem, ok := result.Item().(item.FilledMap)
	if !ok || !mapItem.HasNativeID || mapItem.NativeID != id || !mapItem.HasCanonicalID || mapItem.CanonicalID != int32(id) {
		t.Fatalf("map result = %#v, want filled map with native and Java ID %d", result.Item(), id)
	}
}

func TestRepairMultiRecipeStripsDataAndRetainsCurses(t *testing.T) {
	t.Parallel()
	first := item.NewStack(item.Bow{}, 1).
		WithDurability(10).
		WithCustomName("forged survivor").
		WithLore("forged lore").
		WithValue("forged", true).
		WithAnvilCost(7).
		AsUnbreakable().
		WithForcedEnchantments(
			item.NewEnchantment(enchantment.Power, 3),
			item.NewEnchantment(enchantment.CurseOfVanishing, 1),
		)
	second := item.NewStack(item.Bow{}, 1).
		WithDurability(20).
		WithForcedEnchantments(item.NewEnchantment(enchantment.Punch, 2))
	expected := item.NewStack(item.Bow{}, 1).
		WithDurability(49).
		WithForcedEnchantments(item.NewEnchantment(enchantment.CurseOfVanishing, 1))

	s := craftingTestSession()
	result := craftValidMulti(t, s, repairMultiRecipe, multiResultItem(expected), []item.Stack{first, second})
	if !result.Equal(expected) || result.CustomName() != "" || len(result.Lore()) != 0 || len(result.Values()) != 0 || result.AnvilCost() != 0 || result.Unbreakable() {
		t.Fatalf("repair result retained stripped data: %v", result)
	}
	if _, ok := result.Enchantment(enchantment.CurseOfVanishing); !ok || len(result.Enchantments()) != 1 {
		t.Fatalf("repair enchantments = %#v, want only vanishing curse", result.Enchantments())
	}
}

func TestRepairMultiRecipeStripsItemNBT(t *testing.T) {
	t.Parallel()
	charged := item.Crossbow{Item: item.NewStack(item.Arrow{}, 1)}
	input := []item.Stack{item.NewStack(charged, 1).WithDurability(100), item.NewStack(charged, 1).WithDurability(100)}
	expected := item.NewStack(item.Crossbow{}, 1).WithDurability(223)
	result := craftValidMulti(t, craftingTestSession(), repairMultiRecipe, multiResultItem(expected), input)
	crossbow, ok := result.Item().(item.Crossbow)
	if !ok || !crossbow.Item.Empty() {
		t.Fatalf("repair result retained charged item: %#v", result.Item())
	}
}

func TestRepairMultiRecipeRejectsInvalidCountAndTampering(t *testing.T) {
	t.Parallel()
	t.Run("stacked input", func(t *testing.T) {
		s := craftingTestSession()
		input := []item.Stack{item.NewStack(craftingStackableDurable{}, 2), item.NewStack(craftingStackableDurable{}, 1)}
		setCraftingInput(t, s, input)
		err := handleCraftingRequest(t, nil, craftingTestHandler(), s, multiCraftingRequest(s, repairMultiRecipe, multiResultItem(item.NewStack(craftingStackableDurable{}, 1)), 0, 1))
		requireRejectedCraft(t, s, err, input)
	})

	t.Run("result data", func(t *testing.T) {
		s := craftingTestSession()
		input := []item.Stack{item.NewStack(item.Bow{}, 1).WithDurability(10), item.NewStack(item.Bow{}, 1).WithDurability(20)}
		setCraftingInput(t, s, input)
		forged := item.NewStack(item.Bow{}, 1).WithDurability(49).WithCustomName("forged")
		err := handleCraftingRequest(t, nil, craftingTestHandler(), s, multiCraftingRequest(s, repairMultiRecipe, multiResultItem(forged), 0, 1))
		requireRejectedCraft(t, s, err, input)
	})
}

type craftingNamedItem string

func (i craftingNamedItem) EncodeItem() (string, int16) { return string(i), 0 }

type craftingStackableDurable struct{}

func (craftingStackableDurable) EncodeItem() (string, int16) { return "test:stackable_durable", 0 }
func (craftingStackableDurable) DurabilityInfo() item.DurabilityInfo {
	return item.DurabilityInfo{MaxDurability: 100, BrokenItem: func() item.Stack { return item.Stack{} }}
}

type mapCraftingProvider struct {
	world.NopProvider
	mu     sync.Mutex
	maps   map[int64]world.MapData
	nextID int64
}

func newMapCraftingProvider() *mapCraftingProvider {
	return &mapCraftingProvider{
		NopProvider: world.NopProvider{},
		maps:        make(map[int64]world.MapData),
		nextID:      42,
	}
}

func (p *mapCraftingProvider) LoadMap(id int64) (world.MapData, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	data, ok := p.maps[id]
	if !ok {
		return world.MapData{}, world.ErrInvalidMapData
	}
	return data, nil
}

func (p *mapCraftingProvider) StoreMap(data world.MapData) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.maps[data.ID] = data
	return nil
}

func (p *mapCraftingProvider) AllocateMapID() (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextID++
	return p.nextID, nil
}

func (p *mapCraftingProvider) CanonicalMapID(id int64) (int32, error) { return int32(id), nil }
func (p *mapCraftingProvider) NativeMapID(id int32) (int64, error)    { return int64(id), nil }

func craftingMapStack() item.Stack {
	return item.NewStack(item.FilledMap{NativeID: 42, HasNativeID: true}, 1)
}

func craftValidMulti(t *testing.T, s *Session, id string, result mc.StackRequestItem, input []item.Stack) item.Stack {
	t.Helper()
	var w *world.World
	if isCartographyRecipe(id) {
		w = world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
		openCartographyTable(t, w, s)
	}
	setCraftingInput(t, s, input)
	consumes := nonEmptySlots(input)
	if err := handleCraftingRequest(t, w, craftingTestHandler(), s, multiCraftingRequest(s, id, result, consumes...)); err != nil {
		t.Fatal(err)
	}
	crafted, _ := s.ui.Item(menu.UIResult)
	return crafted
}

func multiCraftingRequest(s *Session, id string, result mc.StackRequestItem, consumes ...int) mc.ItemStackRequest {
	s.recipes[1] = recipe.NewMulti(uuid.MustParse(id))
	actions := []mc.StackRequestAction{
		&mc.CraftRecipeStackRequestAction{RecipeNetworkID: 1, NumberOfCrafts: 1},
		&mc.CraftResultsDeprecatedStackRequestAction{TimesCrafted: 1, ResultItems: []mc.StackRequestItem{result}},
	}
	offset := gridOffset(s)
	cartography := isCartographyMenu(s)
	for _, inputSlot := range consumes {
		slot := offset + inputSlot
		stack, _ := s.ui.Item(slot)
		source := craftingSlot(slot, item_id(stack))
		if cartography {
			container := mc.ContainerCartographyInput
			if inputSlot == 1 {
				container = mc.ContainerCartographyAdditional
			}
			source.Container = mc.FullContainerName{ContainerID: byte(container)}
		}
		actions = append(actions, &mc.ConsumeStackRequestAction{
			Count:  1,
			Source: source,
		})
	}
	return mc.ItemStackRequest{RequestID: -1, Actions: actions}
}

func requireRejectedCraft(t *testing.T, s *Session, err error, input []item.Stack) {
	t.Helper()
	if err == nil {
		t.Fatal("craft succeeded, want rejection")
	}
	for slot, want := range input {
		got, _ := s.ui.Item(gridOffset(s) + slot)
		if !got.Equal(want) {
			t.Fatalf("input slot %d = %v, want resynchronised %v", slot, got, want)
		}
	}
	if result, _ := s.ui.Item(menu.UIResult); !result.Empty() {
		t.Fatalf("rejected craft produced %v", result)
	}
	pk, ok := (s.testPacket()).(*mc.ItemStackResponsePacket)
	if !ok || len(pk.Responses) != 1 || pk.Responses[0].Status != mc.ItemStackResponseStatusError {
		t.Fatalf("rejected craft response = %#v", pk)
	}
}

func multiResultItem(stack item.Stack) mc.StackRequestItem {
	name, meta := stack.Item().EncodeItem()
	return mc.StackRequestItem{
		Identifier:    name,
		MetadataValue: uint32(meta),
		Count:         uint16(stack.Count()),
		NBTData:       networkItemNBT(stack),
	}
}

func setCraftingInput(t *testing.T, s *Session, input []item.Stack) {
	t.Helper()
	for slot, stack := range input {
		if err := s.ui.SetItem(gridOffset(s)+slot, stack); err != nil {
			t.Fatal(err)
		}
	}
}

func nonEmptySlots(input []item.Stack) []int {
	slots := make([]int, 0, len(input))
	for slot, stack := range input {
		if !stack.Empty() {
			slots = append(slots, slot)
		}
	}
	return slots
}

// craftingTestSession returns a session of no connection and no player,
// whose requests run as batches over its inventories (batchController).
func craftingTestSession() *Session {
	return &Session{
		br:          world.DefaultBlockRegistry,
		recipes:     make(map[uint32]recipe.Recipe),
		ui:          inventory.New(51, nil),
		inv:         inventory.New(36, nil),
		offHand:     inventory.New(1, nil),
		holdPackets: 1,
	}
}

// handleCraftingRequest handles req for s with h as the session handles a
// request of its client, in a transaction of w, or of a world of its own if
// w is nil: the batch of the request runs over the inventories of s.
func handleCraftingRequest(t testing.TB, w *world.World, h *ItemStackRequestHandler, s *Session, req mc.ItemStackRequest) (err error) {
	t.Helper()
	if w == nil {
		w = world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
		t.Cleanup(func() { _ = w.Close() })
	}
	<-w.Exec(func(tx *world.Tx) { err = h.handleRequest(req, s, tx, batchController{tx: tx, s: s}) })
	return err
}

// openTestMenu opens the menu of b, placed in a world of its own, as the
// menu the player of s has open.
func openTestMenu(t testing.TB, s *Session, b world.Block) *menu.Menu {
	t.Helper()
	w, pos := testMenuWorld(t)
	var m *menu.Menu
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, b, nil)
		m = menu.OpenBlock(tx, pos, s, s.enderChest)
	})
	s.menu.Store(m)
	return m
}

// testMenuWorlds holds the world openTestMenu places the blocks of a test in,
// one world for each test, and the number of blocks placed in it. A test
// that opens hundreds of menus, as TestAutoCraftOutcomeIsStable does, kept as
// many worlds until it ended, which took gigabytes under the race detector.
var testMenuWorlds sync.Map // testing.TB → *testMenuWorldOf

type testMenuWorldOf struct {
	w *world.World
	n atomic.Int32
}

// testMenuWorld returns the world of the menus of t and a position in it no
// menu of t was opened at, so that the menus of a test stay apart as they
// did in worlds of their own.
func testMenuWorld(t testing.TB) (*world.World, cube.Pos) {
	t.Helper()
	v, ok := testMenuWorlds.Load(t)
	if !ok {
		mw := &testMenuWorldOf{w: world.Config{Synchronous: true, RandomTickSpeed: -1}.New()}
		var loaded bool
		if v, loaded = testMenuWorlds.LoadOrStore(t, mw); loaded {
			_ = mw.w.Close()
		} else {
			t.Cleanup(func() {
				testMenuWorlds.Delete(t)
				_ = mw.w.Close()
			})
		}
	}
	mw := v.(*testMenuWorldOf)
	// The blocks of a test are placed each at a position of its own, eight
	// to a row, two blocks apart.
	i := int(mw.n.Add(1)) - 1
	return mw.w, cube.Pos{(i % 8) * 2, 0, (i / 8) * 2}
}

// largeCraftingTestSession returns a session with a crafting table open, of
// the grid of 3x3.
func largeCraftingTestSession(t testing.TB) *Session {
	s := craftingTestSession()
	openCraftingTable(t, s)
	return s
}

// openCraftingTable opens a crafting table as the menu the player of s has
// open, in the window of a crafting table.
func openCraftingTable(t testing.TB, s *Session) {
	t.Helper()
	openTestMenu(t, s, block.CraftingTable{})
	s.openedContainerID.Store(uint32(mc.ContainerTypeWorkbench))
}

// openCartographyTable opens a cartography table in w as the menu the player
// of s has open, in the window of a cartography table.
func openCartographyTable(t testing.TB, w *world.World, s *Session) {
	t.Helper()
	pos := cube.Pos{0, 64, 0}
	var m *menu.Menu
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, block.CartographyTable{}, nil)
		m = menu.OpenBlock(tx, pos, s, s.enderChest)
	})
	s.menu.Store(m)
	s.openedContainerID.Store(uint32(mc.ContainerTypeCartography))
}

func isCartographyRecipe(id string) bool {
	switch id {
	case mapCloningCartographyMultiRecipe, mapExtendingCartographyMultiRecipe, mapLockingMultiRecipe:
		return true
	}
	return false
}

func isCartographyMenu(s *Session) bool {
	return s.menu.Load() != nil && s.menu.Load().Kind() == menu.Cartography
}

// gridOffset returns the UI slot of the first slot of the crafting grid or
// cartography inputs of the menu the player of s has open.
func gridOffset(s *Session) int {
	if isCartographyMenu(s) {
		return menu.UICartographyInput
	}
	first, _ := s.menu.Load().Grid()
	return first
}

func craftingTestHandler() *ItemStackRequestHandler {
	return &ItemStackRequestHandler{
		changes:         make(map[byte]map[byte]changeInfo),
		responseChanges: make(map[int32]map[*inventory.Inventory]map[byte]responseChange),
	}
}

func craftingSlot(slot int, stackID int32) mc.StackRequestSlotInfo {
	return mc.StackRequestSlotInfo{
		Container:      mc.FullContainerName{ContainerID: mc.ContainerCraftingInput},
		Slot:           byte(slot),
		StackNetworkID: stackID,
	}
}

// TestCartographyTableLocksMapsInItsOwnSlots checks the cartography table:
// the client crafts its map recipes from the table's input and additional
// slots, not from the crafting grid.
func TestCartographyTableLocksMapsInItsOwnSlots(t *testing.T) {
	t.Parallel()
	w, _ := mapCraftingWorld(t, world.MapData{ID: 42, Scale: 1, Colors: make([]byte, 128*128)})
	s := craftingTestSession()
	pos := cube.Pos{0, 64, 0}
	s.openedContainerID.Store(uint32(mc.ContainerTypeCartography))
	glass := item.NewStack(craftingNamedItem("minecraft:glass_pane"), 1)
	if err := s.ui.SetItem(menu.UICartographyInput, craftingMapStack()); err != nil {
		t.Fatal(err)
	}
	if err := s.ui.SetItem(menu.UICartographyInput+1, glass); err != nil {
		t.Fatal(err)
	}
	s.recipes[1] = recipe.NewMulti(uuid.MustParse(mapLockingMultiRecipe))
	consume := func(container byte, slot int) mc.StackRequestAction {
		stack, _ := s.ui.Item(slot)
		return &mc.ConsumeStackRequestAction{
			Count: 1,
			Source: mc.StackRequestSlotInfo{
				Container: mc.FullContainerName{ContainerID: container}, Slot: byte(slot), StackNetworkID: item_id(stack),
			},
		}
	}
	req := mc.ItemStackRequest{RequestID: -1, Actions: []mc.StackRequestAction{
		&mc.CraftRecipeStackRequestAction{RecipeNetworkID: 1, NumberOfCrafts: 1},
		&mc.CraftResultsDeprecatedStackRequestAction{TimesCrafted: 1, ResultItems: []mc.StackRequestItem{multiResultItem(craftingMapStack())}},
		consume(mc.ContainerCartographyInput, menu.UICartographyInput),
		consume(mc.ContainerCartographyAdditional, menu.UICartographyInput+1),
	}}
	var craftErr error
	if err := w.Do(func(tx *world.Tx) {
		tx.SetBlock(pos, block.CartographyTable{}, nil)
		s.menu.Store(menu.OpenBlock(tx, pos, s, nil))
		craftErr = craftingTestHandler().handleRequest(req, s, tx, batchController{tx: tx, s: s})
	}).Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if craftErr != nil {
		t.Fatal(craftErr)
	}
	result, _ := s.ui.Item(menu.UIResult)
	requireMapTransition(t, result, 43)
	for slot := menu.UICartographyInput; slot <= menu.UICartographyInput+1; slot++ {
		if left, _ := s.ui.Item(slot); !left.Empty() {
			t.Fatalf("cartography slot %d kept %v after the craft", slot, left)
		}
	}
}

// TestMultiRecipeConsumesInSlotOrder repairs two bows of the grid: each
// write of the UI inventory sends the whole of it, so the order the inputs
// are consumed in is what the client is sent. It must be the order of the
// slots, every time.
func TestMultiRecipeConsumesInSlotOrder(t *testing.T) {
	for range 50 {
		s := craftingTestSession()
		first := item.NewStack(item.Bow{}, 1).WithDurability(10)
		second := item.NewStack(item.Bow{}, 1).WithDurability(20)
		_ = s.ui.SetItem(menu.UICraftingSmall, first)
		_ = s.ui.SetItem(menu.UICraftingSmall+1, second)
		s.recipes[1] = recipe.NewMulti(uuid.MustParse(repairMultiRecipe))
		var writes []int
		s.ui.SlotFunc(func(slot int, _, _ item.Stack) { writes = append(writes, slot) })

		h := craftingTestHandler()
		err := handleCraftingRequest(t, nil, h, s, mc.ItemStackRequest{RequestID: -1, Actions: []mc.StackRequestAction{
			&mc.CraftRecipeStackRequestAction{RecipeNetworkID: 1, NumberOfCrafts: 1},
			&mc.CraftResultsDeprecatedStackRequestAction{TimesCrafted: 1, ResultItems: []mc.StackRequestItem{multiResultItem(item.NewStack(item.Bow{}, 1).WithDurability(49))}},
			// The client names the second slot first: the order of the
			// actions does not choose it either.
			&mc.ConsumeStackRequestAction{Count: 1, Source: craftingSlot(menu.UICraftingSmall+1, item_id(second))},
			&mc.ConsumeStackRequestAction{Count: 1, Source: craftingSlot(menu.UICraftingSmall, item_id(first))},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if len(writes) < 2 || writes[0] != menu.UICraftingSmall || writes[1] != menu.UICraftingSmall+1 {
			t.Fatalf("the UI slots were written in the order %v, want %d and %d first", writes, menu.UICraftingSmall, menu.UICraftingSmall+1)
		}
	}
}
