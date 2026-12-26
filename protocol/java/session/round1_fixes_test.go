package session

import (
	"net"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestBrewingStandContainerSetDataBounds(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	var m *menu.Menu
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.NewBrewingStand(), nil)
		m = menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)
		s.menuMu.Lock()
		s.menuContainerID = 3
		s.menuMu.Unlock()
		s.sendInitialMenuProperties(m, tx, 3)
	})
	s.ViewBrewingUpdate(0, 100*time.Millisecond, 0, 10, 0, 20)
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CContainerSetDataPacket)
		return ok
	}, 2)

	var seenIDs []int16
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if d, ok := pk.(*v777.PlayS2CContainerSetDataPacket); ok {
			if d.IDField >= 2 {
				t.Fatalf("brewing stand emitted out-of-bounds ContainerSetData IDField=%d (val=%d)", d.IDField, d.Value)
			}
			seenIDs = append(seenIDs, d.IDField)
		}
	}
	cap.mu.Unlock()
	if len(seenIDs) != 4 || seenIDs[0] != 0 || seenIDs[1] != 1 || seenIDs[2] != 0 || seenIDs[3] != 1 {
		t.Fatalf("brewing stand ContainerSetData IDs = %v, want [0 1 0 1]", seenIDs)
	}
}

func TestRecipeCacheFreshSlicesAndInvalidate(t *testing.T) {
	invalidateRecipeCache()
	first := recipesForBlock("crafting_table")
	blockRecipeCache.mu.Lock()
	if blockRecipeCache.count < 0 {
		blockRecipeCache.mu.Unlock()
		t.Fatal("expected populated blockRecipeCache.count >= 0")
	}
	blockRecipeCache.mu.Unlock()

	invalidateRecipeCache()
	blockRecipeCache.mu.Lock()
	if blockRecipeCache.built || blockRecipeCache.count != -1 {
		built, count := blockRecipeCache.built, blockRecipeCache.count
		blockRecipeCache.mu.Unlock()
		t.Fatalf("invalidateRecipeCache left built=%v count=%d, want built=false count=-1", built, count)
	}
	blockRecipeCache.mu.Unlock()

	second := recipesForBlock("crafting_table")
	if len(first) > 0 && len(second) > 0 && &first[0] == &second[0] {
		t.Fatal("recipesForBlock reused backing array across rebuild instead of allocating fresh slice")
	}
}

func TestAllowHasJoinedPerIPBeforeGlobal(t *testing.T) {
	l := &Listener{
		hasJoinedIP: make(map[string]*ipRateBucket),
	}
	attacker := &net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 12345}
	legit := &net.TCPAddr{IP: net.ParseIP("198.51.100.2"), Port: 12345}

	// Exhaust attacker's per-IP burst.
	for range int(hasJoinedPerIPBurst) {
		if !l.allowHasJoined(attacker) {
			t.Fatal("attacker should be allowed within per-IP burst")
		}
	}
	// Further spam from attacker must not drain global tokens.
	for range 200 {
		if l.allowHasJoined(attacker) {
			t.Fatal("attacker exceeded per-IP burst and should be denied")
		}
	}
	if !l.allowHasJoined(legit) {
		t.Fatal("legitimate IP was starved by attacker flooding per-IP limit")
	}
}

func TestPaintingAnchorPosEvenDimensions(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	anchor := cube.Pos{10, 65, -4}
	cases := []struct {
		name   string
		facing cube.Direction
		motive entity.PaintingMotive
	}{
		{"north 2x2", cube.North, entity.PaintingMotive{Name: "SkullAndRoses", Width: 2, Height: 2}},
		{"south 2x2", cube.South, entity.PaintingMotive{Name: "SkullAndRoses", Width: 2, Height: 2}},
		{"east 4x2", cube.East, entity.PaintingMotive{Name: "Fighters", Width: 4, Height: 2}},
		{"west 4x4", cube.West, entity.PaintingMotive{Name: "Pointer", Width: 4, Height: 4}},
		{"north 1x1", cube.North, entity.PaintingMotive{Name: "Kebab", Width: 1, Height: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, cap := newCapturingSession(t)
			<-w.Exec(func(tx *world.Tx) {
				h := entity.NewPainting(world.EntitySpawnOpts{}, anchor, tc.facing, tc.motive)
				added := tx.AddEntity(h)
				s.ViewEntity(added)
			})
			s.flushPendingNow(t)
			waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
				_, ok := pk.(*v777.PlayS2CAddEntityPacket)
				return ok
			}, 1)

			var got v777.Vec3
			found := false
			cap.mu.Lock()
			for _, pk := range cap.packets {
				if add, ok := pk.(*v777.PlayS2CAddEntityPacket); ok {
					got = add.Pos
					found = true
					break
				}
			}
			cap.mu.Unlock()
			if !found {
				t.Fatal("expected PlayS2CAddEntityPacket")
			}
			want := v777.Vec3{X: float64(anchor[0]), Y: float64(anchor[1]), Z: float64(anchor[2])}
			if got != want {
				t.Fatalf("AddEntity.Pos = %+v, want anchor %+v", got, want)
			}
		})
	}
}

type round1ActionControllable struct {
	shieldTestControllable
	usingItem bool
	mode      world.GameMode
	destroyed []cube.Pos
	flying    bool
	swimming  bool
	onGround  bool
	effects   []effect.Effect
}

func (c *round1ActionControllable) UsingItem() bool           { return c.usingItem }
func (c *round1ActionControllable) GameMode() world.GameMode  { return c.mode }
func (c *round1ActionControllable) CanReach(mgl64.Vec3) bool  { return true }
func (c *round1ActionControllable) DestroyBlock(pos cube.Pos) { c.destroyed = append(c.destroyed, pos) }
func (c *round1ActionControllable) Flying() bool              { return c.flying }
func (c *round1ActionControllable) Swimming() bool            { return c.swimming }
func (c *round1ActionControllable) StopSwimming()             { c.swimming = false }
func (c *round1ActionControllable) OnGround() bool            { return c.onGround }
func (c *round1ActionControllable) Effects() []effect.Effect  { return c.effects }
func (c *round1ActionControllable) Gliding() bool             { return false }
func (c *round1ActionControllable) Sprinting() bool           { return true }
func (c *round1ActionControllable) SteerVehicle(float64, float64, bool) bool {
	return false
}

func TestShieldSneakAndUsingItemGuards(t *testing.T) {
	s, _ := newCapturingSession(t)
	shield := item.NewStack(item.Shield{}, 1)
	c := &round1ActionControllable{
		shieldTestControllable: shieldTestControllable{
			offHand:  shield,
			sneaking: true,
		},
		mode: world.GameModeSurvival,
	}
	// Player starts sneaking manually, then raises shield -> shieldForcedSneak is false.
	s.startShieldBlock(c, true)
	if s.shieldForcedSneak.Load() {
		t.Fatal("expected shieldForcedSneak=false when already sneaking")
	}
	// Releasing shift while still blocking shield must preserve sneaking and set shieldForcedSneak=true.
	_ = s.handlePlayerInput(&v777.PlayC2SPlayerInputPacket{Flags: 0}, nil, c)
	if !c.sneaking || !s.shieldForcedSneak.Load() {
		t.Fatalf("after releasing shift while blocking: sneaking=%v forced=%v, want true/true",
			c.sneaking, s.shieldForcedSneak.Load())
	}
	// Release use item stops shield block and also calls ReleaseItem when UsingItem() is true.
	c.usingItem = true
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionReleaseUseItem}, nil, c)
	if s.blockingShield.Load() || c.sneaking || c.released != 1 {
		t.Fatalf("ActionReleaseUseItem: shield=%v sneak=%v released=%d, want false/false/1",
			s.blockingShield.Load(), c.sneaking, c.released)
	}
	// Off-hand shield block must be ignored while UsingItem() is true.
	c.usingItem = true
	_ = s.handleUseItem(&v777.PlayC2SUseItemPacket{Hand: v777.HandOff}, nil, c)
	if s.blockingShield.Load() {
		t.Fatal("HandOff UseItem started shield block while UsingItem() was true")
	}
	_ = s.handleUseItemOn(&v777.PlayC2SUseItemOnPacket{
		Hand: v777.HandOff,
		Hit:  v777.BlockHitResult{Pos: java.Position{X: 0, Y: 64, Z: 0}},
	}, nil, c)
	if s.blockingShield.Load() {
		t.Fatal("HandOff UseItemOn started shield block while UsingItem() was true")
	}
}

func TestStartDestroyBlockEffectiveInstantFireAndCreativeSword(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	pos := cube.Pos{0, 64, 0}
	s, _ := newCapturingSession(t)

	<-w.Exec(func(tx *world.Tx) {
		// Fire on clicked face routes to StartBreaking, not DestroyBlock.
		tx.SetBlock(pos, block.Stone{}, nil)
		tx.SetBlock(pos.Side(cube.FaceUp), block.Fire{}, nil)
		c := &round1ActionControllable{mode: world.GameModeSurvival, onGround: true}
		_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
			Action:    v777.ActionStartDestroyBlock,
			Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
			Direction: uint8(cube.FaceUp),
		}, tx, c)
		if len(c.destroyed) != 0 || len(c.breaks) != 1 {
			t.Fatalf("fire-on-face: destroyed=%v breaks=%v, want 0/1", c.destroyed, c.breaks)
		}

		// Creative holding a sword must not call DestroyBlock.
		tx.SetBlock(pos.Side(cube.FaceUp), block.Air{}, nil)
		cCreative := &round1ActionControllable{
			shieldTestControllable: shieldTestControllable{
				mainHand: item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1),
			},
			mode:     world.GameModeCreative,
			onGround: true,
		}
		_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
			Action:    v777.ActionStartDestroyBlock,
			Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
			Direction: uint8(cube.FaceUp),
		}, tx, cCreative)
		if len(cCreative.destroyed) != 0 || cCreative.aborted != 1 {
			t.Fatalf("creative sword: destroyed=%v aborted=%d, want 0/1", cCreative.destroyed, cCreative.aborted)
		}

		// Survival instant-break via Efficiency V diamond pickaxe on netherrack (BreakDuration <= 50ms).
		tx.SetBlock(pos, block.Netherrack{}, nil)
		effPick := item.NewStack(item.Pickaxe{Tier: item.ToolTierDiamond}, 1).
			WithEnchantments(item.NewEnchantment(enchantment.Efficiency, 5))
		cInst := &round1ActionControllable{
			shieldTestControllable: shieldTestControllable{mainHand: effPick},
			mode:                   world.GameModeSurvival,
			onGround:               true,
		}
		_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
			Action:    v777.ActionStartDestroyBlock,
			Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
			Direction: uint8(cube.FaceUp),
		}, tx, cInst)
		if len(cInst.destroyed) != 1 || len(cInst.breaks) != 0 {
			t.Fatalf("effective instant-break: destroyed=%v breaks=%v, want 1/0", cInst.destroyed, cInst.breaks)
		}
	})
}

func TestLoomSelectablePatternsAndButtonSetData(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	s.ui = inventory.New(54, nil)
	s.inv = inventory.New(36, nil)
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Loom{}, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)
	})
	s.menuMu.Lock()
	s.menuContainerID = 4
	s.menuMu.Unlock()

	// Empty pattern slot => #minecraft:no_item_required.
	noItem := loomSelectablePatterns(s.table(), s.ui)
	if len(noItem) != 32 {
		t.Fatalf("len(no_item_required) = %d, want 32", len(noItem))
	}
	// Creeper pattern item => only creeper pattern.
	_ = s.ui.SetItem(menu.UILoomPattern, item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1))
	creeper := loomSelectablePatterns(s.table(), s.ui)
	if len(creeper) != 1 || creeper[0] != block.CreeperBannerPattern() {
		t.Fatalf("creeper selectable patterns = %v, want [creeper]", creeper)
	}
	// Non-pattern item => empty.
	_ = s.ui.SetItem(menu.UILoomPattern, item.NewStack(item.Stick{}, 1))
	if got := loomSelectablePatterns(s.table(), s.ui); len(got) != 0 {
		t.Fatalf("non-pattern item selectable patterns = %v, want empty", got)
	}

	// Button click sends ContainerSetData{IDField: 0, Value: ButtonID}.
	_ = s.ui.SetItem(menu.UILoomPattern, item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1))
	c := &stubControllable{s: s, inv: s.inv, ui: s.ui}
	_ = s.handleContainerButtonClick(&v777.PlayC2SContainerButtonClickPacket{ContainerID: 4, ButtonID: 0}, nil, c)
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		d, ok := pk.(*v777.PlayS2CContainerSetDataPacket)
		return ok && d.ContainerID == 4 && d.IDField == 0 && d.Value == 0
	}, 1)

	found := false
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if d, ok := pk.(*v777.PlayS2CContainerSetDataPacket); ok && d.ContainerID == 4 && d.IDField == 0 && d.Value == 0 {
			found = true
			break
		}
	}
	cap.mu.Unlock()
	if !found {
		t.Fatal("expected ContainerSetData{ContainerID:4, IDField:0, Value:0} after loom button click")
	}
}

func TestEnchantmentOptionsResetOnEmptyAndNonEnchantable(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	s.ui = inventory.New(54, nil)
	s.inv = inventory.New(36, nil)
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.EnchantingTable{}, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)
	})
	s.menuMu.Lock()
	s.menuContainerID = 5
	s.menuMu.Unlock()

	ex := s.extras()
	s.onUISlotChange(ex, menu.UIEnchantingInput, item.Stack{})
	s.onUISlotChange(ex, menu.UIEnchantingInput, item.NewStack(item.Stick{}, 1))
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		d, ok := pk.(*v777.PlayS2CContainerSetDataPacket)
		return ok && d.ContainerID == 5 && d.IDField == 0 && d.Value == 0
	}, 2)

	zeroCosts := 0
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if d, ok := pk.(*v777.PlayS2CContainerSetDataPacket); ok && d.ContainerID == 5 && d.IDField == 0 && d.Value == 0 {
			zeroCosts++
		}
	}
	cap.mu.Unlock()
	if zeroCosts != 2 {
		t.Fatalf("expected 2 enchantment option reset packets (cost[0]=0), got %d", zeroCosts)
	}
}

func TestQuickMoveTargetsNoSelfMoveInMainInventory(t *testing.T) {
	s, _ := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	targets := s.quickMoveTargets(nil, 15)
	if len(targets) != 9 {
		t.Fatalf("main inventory quickMoveTargets len = %d, want 9 (hotbar only)", len(targets))
	}
	for _, sl := range targets {
		if sl.Index < 0 || sl.Index >= 9 {
			t.Fatalf("main inventory quickMoveTargets included non-hotbar slot %d", sl.Index)
		}
	}
	hotbarTargets := s.quickMoveTargets(nil, 36)
	if len(hotbarTargets) != 27 {
		t.Fatalf("hotbar quickMoveTargets len = %d, want 27", len(hotbarTargets))
	}
}

func TestUpdateSwimmingStateStopsWhenFlying(t *testing.T) {
	s, _ := newCapturingSession(t)
	c := &round1ActionControllable{flying: true, swimming: true}
	s.updateSwimmingState(nil, c)
	if c.swimming {
		t.Fatal("expected updateSwimmingState to stop swimming while flying")
	}
}

type namedTestBlock struct {
	block.Stone
	name string
}

func (b namedTestBlock) EncodeBlock() (string, map[string]any) { return b.name, nil }

func TestBlockHitSoundNameOrderingAndBedSuffix(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"minecraft:bedrock", "minecraft:block.stone.hit"},
		{"minecraft:red_bed", "minecraft:block.wool.hit"},
		{"minecraft:bed", "minecraft:block.wool.hit"},
		{"minecraft:iron_door", "minecraft:block.metal.hit"},
		{"minecraft:iron_trapdoor", "minecraft:block.metal.hit"},
		{"minecraft:copper_door", "minecraft:block.copper.hit"},
		{"minecraft:copper_trapdoor", "minecraft:block.copper.hit"},
		{"minecraft:nether_brick_fence", "minecraft:block.nether_bricks.hit"},
		{"minecraft:oak_door", "minecraft:block.wood.hit"},
	}
	for _, tc := range cases {
		if got := blockHitSoundName(namedTestBlock{name: tc.name}); got != tc.want {
			t.Fatalf("blockHitSoundName(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMapCellPreservesFlowingWaterLevel(t *testing.T) {
	bm := blockMapFor(world.DefaultBlockRegistry)
	flowingWaterRID := bm.reg.BlockRuntimeID(block.Water{Depth: 3, Still: false})
	sourceSID, _ := bm.mapCell(bm.airRID, bm.waterSourceRID, 0)
	flowingSID, _ := bm.mapCell(bm.airRID, flowingWaterRID, 0)
	wantFlowing := bm.dry[flowingWaterRID]
	if flowingSID != wantFlowing {
		t.Fatalf("flowing water mapCell = %d, want dry[flowingWaterRID]=%d", flowingSID, wantFlowing)
	}
	if flowingSID == sourceSID {
		t.Fatalf("flowing water (depth 3) collapsed to source water state %d", sourceSID)
	}
}

func (s *Session) flushPendingNow(t *testing.T) {
	t.Helper()
	s.packetsMu.Lock()
	batch := s.pendingPackets
	s.pendingPackets = nil
	s.packetsMu.Unlock()
	if len(batch) > 0 {
		s.writeBatch(batch)
	}
}

func waitForMatchingPackets(t *testing.T, cap *packetCapture, match func(v777.Packet) bool, want int) {
	t.Helper()
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		n := 0
		cap.mu.Lock()
		for _, pk := range cap.packets {
			if match(pk) {
				n++
			}
		}
		cap.mu.Unlock()
		if n >= want || time.Now().After(deadline) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}
