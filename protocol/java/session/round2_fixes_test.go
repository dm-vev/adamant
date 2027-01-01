package session

import (
	"errors"
	"sync"
	"testing"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

type round2Controllable struct {
	stubControllable
	tx      *world.Tx
	menu    *menu.Menu
	xp      int
	dropped []item.Stack
	closed  bool
}

func (c *round2Controllable) ExperienceLevel() int     { return c.xp }
func (c *round2Controllable) SetExperienceLevel(l int) { c.xp = l }
func (c *round2Controllable) Drop(s item.Stack) int {
	c.dropped = append(c.dropped, s)
	return s.Count()
}
func (c *round2Controllable) Inventory() *inventory.Inventory { return c.inv }
func (c *round2Controllable) CloseMenu(clientRequested bool) {
	c.closed = true
	if c.s != nil {
		m := c.menu
		c.menu = nil
		if m != nil {
			c.s.CloseMenu(m, clientRequested)
		}
	}
}
func (c *round2Controllable) BeginMenu(namer menu.Namer) *menu.Tx {
	return menu.Begin(menu.Opts{
		Tx:     c.tx,
		Owner:  c,
		Inv:    menu.Inventories{Main: c.inv, OffHand: c.offHand, Armour: c.armour, UI: c.ui},
		Menu:   c.menu,
		Viewer: c.s,
		Name:   namer,
	})
}
func (c *round2Controllable) TurnLecternPage(pos cube.Pos, page int) error {
	l, ok := c.tx.Block(pos).(block.Lectern)
	if !ok {
		return nil
	}
	return l.TurnPage(pos, c.tx, page)
}
func (c *round2Controllable) TakeLecternBook(pos cube.Pos) error {
	if !c.CanReach(pos.Vec3Middle()) || !c.GameMode().AllowsInteraction() {
		return errors.New("disallowed")
	}
	l, ok := c.tx.Block(pos).(block.Lectern)
	if !ok || l.Book.Empty() {
		return errors.New("empty")
	}
	book := l.Book
	l.Book, l.Page, l.Powered = item.Stack{}, 0, false
	c.tx.SetBlock(pos, l, nil)
	block.NotifyComparatorUpdate(pos, c.tx)
	if n, err := c.inv.AddItem(book); err != nil || n < book.Count() {
		if rem := book.Grow(-n); !rem.Empty() {
			c.Drop(rem)
		}
	}
	return nil
}

type multiOutHoneySugarRecipe struct{}

func (multiOutHoneySugarRecipe) Block() string { return "crafting_table" }
func (multiOutHoneySugarRecipe) Match(input []recipe.Item) ([]item.Stack, bool) {
	nonEmpty := 0
	for _, it := range input {
		st, ok := it.(item.Stack)
		if !ok || st.Empty() {
			continue
		}
		if _, isHoney := st.Item().(item.HoneyBottle); !isHoney {
			return nil, false
		}
		nonEmpty++
	}
	if nonEmpty != 1 {
		return nil, false
	}
	return []item.Stack{
		item.NewStack(item.Sugar{}, 3),
		item.NewStack(item.GlassBottle{}, 1),
	}, true
}

var registerMultiOutOnce sync.Once

func ensureMultiOutHoneySugarRecipe() {
	registerMultiOutOnce.Do(func() {
		recipe.RegisterDynamic(multiOutHoneySugarRecipe{})
	})
}

func TestMultiOutputCraftingPickupQuickMoveAndThrow(t *testing.T) {
	ensureMultiOutHoneySugarRecipe()

	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		// 1. Pickup: primary (sugar x3) goes to cursor, secondary (glass bottle x1) goes to inv.
		s, _ := newCapturingSession(t)
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)
		s.conf.BlockRegistry = w.BlockRegistry()
		s.dimMu.Lock()
		s.blockReg = w.BlockRegistry()
		s.dimMu.Unlock()
		c := &round2Controllable{stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui}, tx: tx}

		_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(item.HoneyBottle{}, 1))
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     0,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		cursor := slotItemOrEmpty(s.ui, menu.UICursor)
		if _, ok := cursor.Item().(item.Sugar); !ok || cursor.Count() != 3 {
			t.Fatalf("pickup cursor = %v, want 3 sugar", cursor)
		}
		slot8 := slotItemOrEmpty(s.inv, 8)
		if _, ok := slot8.Item().(item.GlassBottle); !ok || slot8.Count() != 1 {
			t.Fatalf("pickup inv[8] = %v, want 1 glass bottle", slot8)
		}
		if !slotItemOrEmpty(s.ui, menu.UICraftingSmall).Empty() {
			t.Fatal("expected honey bottle to be consumed on pickup")
		}

		// 2. Pickup with full inventory: secondary drops instead of being lost.
		for i := range 36 {
			_ = s.inv.SetItem(i, item.NewStack(item.Stick{}, 64))
		}
		_ = s.ui.SetItem(menu.UICursor, item.Stack{})
		_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(item.HoneyBottle{}, 1))
		c.dropped = nil
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     0,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		if len(c.dropped) != 1 {
			t.Fatalf("pickup full inv dropped %d stacks, want 1 glass bottle", len(c.dropped))
		}
		if _, ok := c.dropped[0].Item().(item.GlassBottle); !ok || c.dropped[0].Count() != 1 {
			t.Fatalf("dropped item = %v, want 1 glass bottle", c.dropped[0])
		}

		// 3. Quick-move with 2 honey bottles: crafts 1 cleanly (leaving 1 intact), outputs both sugar and bottle.
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)
		c.inv, c.ui, c.dropped = s.inv, s.ui, nil
		_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(item.HoneyBottle{}, 2))
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     0,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputQuickMove,
		}, tx, c)
		var sugarCount, bottleCount int
		for i := range 36 {
			st := slotItemOrEmpty(s.inv, i)
			if _, ok := st.Item().(item.Sugar); ok {
				sugarCount += st.Count()
			}
			if _, ok := st.Item().(item.GlassBottle); ok {
				bottleCount += st.Count()
			}
		}
		if sugarCount != 3 || bottleCount != 1 {
			t.Fatalf("quick-move got sugar=%d bottle=%d, want 3/1", sugarCount, bottleCount)
		}
		if rem := slotItemOrEmpty(s.ui, menu.UICraftingSmall); rem.Count() != 1 {
			t.Fatalf("quick-move remaining honey bottle count = %d, want 1", rem.Count())
		}

		// 4. Throw: primary dropped, secondary moved to inventory.
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)
		c.inv, c.ui, c.dropped = s.inv, s.ui, nil
		_ = s.ui.SetItem(menu.UICraftingSmall, item.NewStack(item.HoneyBottle{}, 1))
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 0,
			SlotNum:     0,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputThrow,
		}, tx, c)
		if len(c.dropped) != 1 {
			t.Fatalf("throw dropped %d stacks, want 1 sugar", len(c.dropped))
		}
		if _, ok := c.dropped[0].Item().(item.Sugar); !ok || c.dropped[0].Count() != 3 {
			t.Fatalf("throw dropped = %v, want 3 sugar", c.dropped[0])
		}
		if st := slotItemOrEmpty(s.inv, 8); st.Count() != 1 {
			t.Fatalf("throw inv[8] = %v, want 1 glass bottle", st)
		}
	})
}

type stubBabyLivingEntity struct {
	stubLivingEntity
	baby bool
}

func (e *stubBabyLivingEntity) Baby() bool { return e.baby }

func TestFrostbiteFallbackMetadataNoIndex16(t *testing.T) {
	for _, proto := range versions.All() {
		tbl, ok := javadata.ForProtocol(proto.Number)
		if !ok || tbl == nil {
			t.Fatalf("missing javadata table for v%d", proto.Number)
		}
		_, wire, fallbackUsed, ok := tbl.ResolveEntityType("minecraft:frostbite")
		if !ok {
			t.Fatalf("v%d: failed to resolve minecraft:frostbite", proto.Number)
		}
		h := newStubHandle("minecraft:frostbite")
		ent := &stubBabyLivingEntity{stubLivingEntity: stubLivingEntity{h: h}, baby: true}
		entries := appendMobMetadata(tbl, nil, nil, ent)
		if proto.Number <= 777 {
			if !fallbackUsed || wire != "minecraft:stray" {
				t.Fatalf("v%d: minecraft:frostbite resolved to (%q, fallback=%v), want (minecraft:stray, true)", proto.Number, wire, fallbackUsed)
			}
			if e, found := findMetaEntry(entries, 16); found {
				t.Fatalf("v%d: frostbite fallback (%s) emitted out-of-range metadata index 16: %+v", proto.Number, wire, e)
			}
		} else if wire == "minecraft:frostbite" {
			if e, found := findMetaEntry(entries, 16); !found || e.Serializer != v777.SerBoolean || !e.Value.(bool) {
				t.Fatalf("v%d: native frostbite missing baby metadata index 16: %+v", proto.Number, entries)
			}
		}
	}
}

func TestEnchantmentOptionsClearedOnContainerClick(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.ui = inventory.New(54, nil)

	// Count() != 1 must not be considered enchantable input.
	if isEnchantableInput(item.NewStack(item.Book{}, 2)) {
		t.Fatal("isEnchantableInput accepted stack with count 2")
	}
	if !isEnchantableInput(item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)) {
		t.Fatal("isEnchantableInput rejected single unenchanted diamond sword")
	}

	var m *menu.Menu
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.EnchantingTable{}, nil)
		m = menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)
		s.menuMu.Lock()
		s.menuContainerID = 6
		s.menuMu.Unlock()

		_ = s.ui.SetItem(menu.UIEnchantingInput, item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1))
		c := &round2Controllable{stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui}, tx: tx, menu: m}
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 6,
			SlotNum:     0,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
	})
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		d, ok := pk.(*v777.PlayS2CContainerSetDataPacket)
		return ok && d.ContainerID == 6 && d.IDField == 0 && d.Value == 0
	}, 1)
	found := false
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if d, ok := pk.(*v777.PlayS2CContainerSetDataPacket); ok && d.ContainerID == 6 && d.IDField == 0 && d.Value == 0 {
			found = true
			break
		}
	}
	cap.mu.Unlock()
	if !found {
		t.Fatal("expected enchantment options reset (IDField=0 Value=0) after container click removed input")
	}
}

func TestAnvilRenameNilVsNonNil(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Anvil{}, nil)

		s, _ := newCapturingSession(t)
		s.inv = inventory.New(36, nil)
		s.ui = inventory.New(54, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)
		s.menuMu.Lock()
		s.menuContainerID = 7
		s.menuMu.Unlock()

		c := &round2Controllable{stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui}, tx: tx, menu: m, xp: 10}
		named := item.NewStack(item.Sword{Tier: item.ToolTierIron}, 1).WithCustomName("Excalibur")
		_ = s.ui.SetItem(menu.UIAnvilInput, named)

		// Without RenameItem packet: no-op result click must fail, keeping custom name and XP intact.
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 7,
			SlotNum:     2,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		if c.xp != 10 {
			t.Fatalf("no-op anvil click charged XP: got %d, want 10", c.xp)
		}
		if got := slotItemOrEmpty(s.ui, menu.UIAnvilInput).CustomName(); got != "Excalibur" {
			t.Fatalf("no-op anvil click altered custom name to %q, want Excalibur", got)
		}

		// Sending RenameItem with the same name as CustomName must still be a no-op.
		_ = s.handleRenameItem(&v777.PlayC2SRenameItemPacket{Name: "Excalibur"}, tx, c)
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 7,
			SlotNum:     2,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		if c.xp != 10 || !s.extras().anvilNameSet || s.extras().anvilName != "Excalibur" {
			t.Fatalf("same-name anvil click: xp=%d anvilNameSet=%v anvilName=%q, want 10/true/Excalibur", c.xp, s.extras().anvilNameSet, s.extras().anvilName)
		}

		// Sending RenameItem with a new name renames the item, charges 1 XP, and clears anvilNameSet.
		_ = s.handleRenameItem(&v777.PlayC2SRenameItemPacket{Name: "Blade"}, tx, c)
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 7,
			SlotNum:     2,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		if c.xp != 9 {
			t.Fatalf("rename anvil click XP = %d, want 9", c.xp)
		}
		if got := slotItemOrEmpty(s.ui, menu.UICursor).CustomName(); got != "Blade" {
			t.Fatalf("renamed cursor item name = %q, want Blade", got)
		}
		if s.extras().anvilNameSet {
			t.Fatal("expected anvilNameSet cleared after successful rename")
		}
	})
}

func TestBeaconInitialMenuProperties(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		b := block.Beacon{Primary: effect.Speed, Secondary: effect.Regeneration}.DecodeNBT(map[string]any{
			"Levels":    int32(4),
			"primary":   int32(1),
			"secondary": int32(10),
		}).(block.Beacon)
		tx.SetBlock(pos, b, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)
		s.menuMu.Lock()
		s.menuContainerID = 8
		s.menuMu.Unlock()
		s.sendInitialMenuProperties(m, tx, 8)
	})
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CContainerSetDataPacket)
		return ok
	}, 3)

	speedID, ok := s.table().MobEffectID("minecraft:speed")
	if !ok {
		t.Fatal("missing minecraft:speed in mob_effect registry")
	}
	regenID, ok := s.table().MobEffectID("minecraft:regeneration")
	if !ok {
		t.Fatal("missing minecraft:regeneration in mob_effect registry")
	}
	got := map[int16]int16{}
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if d, ok := pk.(*v777.PlayS2CContainerSetDataPacket); ok && d.ContainerID == 8 {
			got[d.IDField] = d.Value
		}
	}
	cap.mu.Unlock()
	if got[0] != 4 || got[1] != int16(speedID+1) || got[2] != int16(regenID+1) {
		t.Fatalf("beacon initial properties = %v, want {0:4 1:%d 2:%d}", got, speedID+1, regenID+1)
	}
}

func TestLecternOpenBookAndButtonIDs(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.ui = inventory.New(54, nil)
	book := item.NewStack(item.WrittenBook{
		Title:  "Manual",
		Author: "Steve",
		Pages:  []string{"p0", "p1", "p2", "p3"},
	}, 1)

	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Lectern{Facing: cube.North, Book: book, Page: 1}, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.OpenMenu(m, tx)
		cid := s.currentMenuContainerID()
		c := &round2Controllable{stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui}, tx: tx, menu: m}

		// Next page (button 2): 1 -> 2.
		_ = s.handleContainerButtonClick(&v777.PlayC2SContainerButtonClickPacket{ContainerID: cid, ButtonID: 2}, tx, c)
		if got := tx.Block(pos).(block.Lectern).Page; got != 2 {
			t.Fatalf("after button 2: page = %d, want 2", got)
		}
		// Prev page (button 1): 2 -> 1.
		_ = s.handleContainerButtonClick(&v777.PlayC2SContainerButtonClickPacket{ContainerID: cid, ButtonID: 1}, tx, c)
		if got := tx.Block(pos).(block.Lectern).Page; got != 1 {
			t.Fatalf("after button 1: page = %d, want 1", got)
		}
		// Jump to page 3 (button 103).
		_ = s.handleContainerButtonClick(&v777.PlayC2SContainerButtonClickPacket{ContainerID: cid, ButtonID: 103}, tx, c)
		if got := tx.Block(pos).(block.Lectern).Page; got != 3 {
			t.Fatalf("after button 103: page = %d, want 3", got)
		}
		// Take book (button 3).
		_ = s.handleContainerButtonClick(&v777.PlayC2SContainerButtonClickPacket{ContainerID: cid, ButtonID: 3}, tx, c)
		if !tx.Block(pos).(block.Lectern).Book.Empty() {
			t.Fatal("expected lectern book to be cleared after button 3")
		}
		if st := slotItemOrEmpty(s.inv, 0); st.Empty() {
			t.Fatal("expected taken book in player inventory")
		}
		if s.menu.Load() != nil {
			t.Fatal("expected lectern menu closed after taking book")
		}
	})
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CContainerSetContentPacket)
		return ok
	}, 1)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		d, ok := pk.(*v777.PlayS2CContainerSetDataPacket)
		return ok && d.IDField == 0
	}, 4)

	var gotBookItem int32
	var pageVals []int16
	cap.mu.Lock()
	for _, pk := range cap.packets {
		switch p := pk.(type) {
		case *v777.PlayS2CContainerSetContentPacket:
			if len(p.Items) == 1 {
				gotBookItem = p.Items[0].Count
			}
		case *v777.PlayS2CContainerSetDataPacket:
			if p.IDField == 0 {
				pageVals = append(pageVals, p.Value)
			}
		}
	}
	cap.mu.Unlock()
	if gotBookItem != 1 {
		t.Fatalf("lectern open slot 0 count = %d, want 1", gotBookItem)
	}
	if len(pageVals) < 4 || pageVals[0] != 1 || pageVals[1] != 2 || pageVals[2] != 1 || pageVals[3] != 3 {
		t.Fatalf("lectern page data packets = %v, want [1 2 1 3]", pageVals)
	}
}

type stubBodyEntity struct {
	stubLivingEntity
	body item.Stack
}

func (e *stubBodyEntity) BodyItem() item.Stack { return e.body }
func (e *stubBodyEntity) EquipmentArmour() (item.Stack, item.Stack, item.Stack, item.Stack) {
	return item.Stack{}, item.Stack{}, item.Stack{}, item.Stack{}
}

func TestBodyItemClearAndInvisible(t *testing.T) {
	s, cap := newCapturingSession(t)
	h := newStubHandle("minecraft:wolf")
	ent := &stubBodyEntity{
		stubLivingEntity: stubLivingEntity{h: h},
		body:             item.NewStack(item.WolfArmor{}, 1),
	}
	entID := s.allocateEntityID(h)

	// 1. Equipped body item sends non-empty EquipmentBody.
	s.ViewEntityArmour(ent)
	// 2. Removing body item must still send EquipmentBody (empty).
	ent.body = item.Stack{}
	s.ViewEntityArmour(ent)
	// 3. Re-equipping while invisible must send EquipmentBody (empty).
	ent.body = item.NewStack(item.WolfArmor{}, 1)
	s.ViewVisibility(ent, world.EnforceInvisible())

	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CSetEquipmentPacket)
		return ok
	}, 3)

	var bodyCounts []int32
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if eq, ok := pk.(*v777.PlayS2CSetEquipmentPacket); ok && eq.EntityID == entID {
			found := false
			for _, sl := range eq.Slots {
				if sl.Slot == v777.EquipmentBody {
					bodyCounts = append(bodyCounts, sl.Item.Count)
					found = true
				}
			}
			if !found {
				t.Fatalf("SetEquipment missing EquipmentBody slot: %+v", eq.Slots)
			}
		}
	}
	cap.mu.Unlock()
	if len(bodyCounts) != 3 || bodyCounts[0] != 1 || bodyCounts[1] != 0 || bodyCounts[2] != 0 {
		t.Fatalf("EquipmentBody counts = %v, want [1 0 0]", bodyCounts)
	}
}

func TestBrewingAndSmelterInitialMenuProperties(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	<-w.Exec(func(tx *world.Tx) {
		brewPos := cube.Pos{1, 64, 0}
		brew := block.NewBrewingStand().DecodeNBT(map[string]any{
			"CookTime":   int16(250),
			"FuelAmount": int16(12),
			"FuelTotal":  int16(20),
		}).(block.BrewingStand)
		tx.SetBlock(brewPos, brew, nil)
		mBrew := menu.OpenBlock(tx, brewPos, s, nil)
		s.menu.Store(mBrew)
		s.sendInitialMenuProperties(mBrew, tx, 10)

		furnPos := cube.Pos{2, 64, 0}
		furn := block.NewFurnace(cube.North).DecodeNBT(map[string]any{
			"BurnTime":     int16(800),
			"BurnDuration": int16(1600),
			"CookTime":     int16(75),
		}).(block.Furnace)
		tx.SetBlock(furnPos, furn, nil)
		mFurn := menu.OpenBlock(tx, furnPos, s, nil)
		s.menu.Store(mFurn)
		s.sendInitialMenuProperties(mFurn, tx, 11)

		blastPos := cube.Pos{3, 64, 0}
		blast := block.NewBlastFurnace(cube.North).DecodeNBT(map[string]any{
			"BurnTime":     int16(400),
			"BurnDuration": int16(800),
			"CookTime":     int16(40),
		}).(block.BlastFurnace)
		tx.SetBlock(blastPos, blast, nil)
		mBlast := menu.OpenBlock(tx, blastPos, s, nil)
		s.menu.Store(mBlast)
		s.sendInitialMenuProperties(mBlast, tx, 12)
	})
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		_, ok := pk.(*v777.PlayS2CContainerSetDataPacket)
		return ok
	}, 10)

	brewProps := map[int16]int16{}
	furnProps := map[int16]int16{}
	blastProps := map[int16]int16{}
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if d, ok := pk.(*v777.PlayS2CContainerSetDataPacket); ok {
			switch d.ContainerID {
			case 10:
				brewProps[d.IDField] = d.Value
			case 11:
				furnProps[d.IDField] = d.Value
			case 12:
				blastProps[d.IDField] = d.Value
			}
		}
	}
	cap.mu.Unlock()
	if brewProps[0] != 250 || brewProps[1] != 12 {
		t.Fatalf("brewing initial props = %v, want {0:250 1:12}", brewProps)
	}
	if furnProps[0] != 100 || furnProps[1] != 200 || furnProps[2] != 75 || furnProps[3] != 200 {
		t.Fatalf("furnace initial props = %v, want {0:100 1:200 2:75 3:200}", furnProps)
	}
	if blastProps[0] != 50 || blastProps[1] != 100 || blastProps[2] != 40 || blastProps[3] != 100 {
		t.Fatalf("blast furnace initial props = %v, want {0:50 1:100 2:40 3:100}", blastProps)
	}
}

func TestLoomSelectedResetOnPatternSlotChange(t *testing.T) {
	w := world.Config{}.New()
	defer w.Close()

	s, cap := newCapturingSession(t)
	s.inv = inventory.New(36, nil)
	s.ui = inventory.New(54, nil)
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		tx.SetBlock(pos, block.Loom{}, nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		s.menu.Store(m)
		s.menuMu.Lock()
		s.menuContainerID = 13
		s.menuMu.Unlock()

		ex := s.extras()
		ex.mu.Lock()
		ex.selectedLoom = 5
		ex.mu.Unlock()

		c := &round2Controllable{stubControllable: stubControllable{s: s, inv: s.inv, ui: s.ui}, tx: tx, menu: m}
		// Place Creeper banner pattern (1 selectable pattern) on cursor and click slot 2.
		_ = s.ui.SetItem(menu.UICursor, item.NewStack(item.BannerPattern{Type: item.CreeperBannerPattern()}, 1))
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 13,
			SlotNum:     2,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		if got := ex.selectedLoom; got != 0 {
			t.Fatalf("after placing creeper pattern: selectedLoom = %d, want 0", got)
		}

		// Remove pattern item from slot 2 -> resets to -1.
		_ = s.handleContainerClick(&v777.PlayC2SContainerClickPacket{
			ContainerID: 13,
			SlotNum:     2,
			ButtonNum:   0,
			ContainerIn: v777.ContainerInputPickup,
		}, tx, c)
		if got := ex.selectedLoom; got != -1 {
			t.Fatalf("after removing pattern: selectedLoom = %d, want -1", got)
		}
	})
	s.flushPendingNow(t)
	waitForMatchingPackets(t, cap, func(pk v777.Packet) bool {
		d, ok := pk.(*v777.PlayS2CContainerSetDataPacket)
		return ok && d.ContainerID == 13 && d.IDField == 0
	}, 2)

	var vals []int16
	cap.mu.Lock()
	for _, pk := range cap.packets {
		if d, ok := pk.(*v777.PlayS2CContainerSetDataPacket); ok && d.ContainerID == 13 && d.IDField == 0 {
			vals = append(vals, d.Value)
		}
	}
	cap.mu.Unlock()
	if len(vals) != 2 || vals[0] != 0 || vals[1] != -1 {
		t.Fatalf("loom ContainerSetData values = %v, want [0 -1]", vals)
	}
}
