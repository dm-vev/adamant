package session

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func validCursorCoord(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f >= -0.5000001 && f <= 1.5000001
}

func breakContextFor(tx *world.Tx, c Controllable) block.BreakContext {
	ctx := block.BreakContext{
		Flying: c.Flying(),
	}
	if g, ok := c.(interface{ OnGround() bool }); ok {
		ctx.Airborne = !g.OnGround()
	}
	if a, ok := c.(interface{ Armour() *inventory.Armour }); ok && a.Armour() != nil {
		_, ctx.AquaAffinity = a.Armour().Helmet().Enchantment(enchantment.AquaAffinity)
	}
	if tx != nil {
		eyePos := cube.PosFromVec3(entity.EyePosition(c))
		if rid, ok := tx.LiquidRID(eyePos); ok {
			kind, _, _ := tx.World().BlockRegistry().LiquidInfo(rid)
			ctx.Underwater = kind == 1
		}
	}
	for _, ef := range c.Effects() {
		switch ef.Type() {
		case effect.Haste:
			ctx.HasteLevel = ef.Level()
		case effect.ConduitPower:
			ctx.ConduitPowerLevel = ef.Level()
		case effect.MiningFatigue:
			ctx.MiningFatigueLevel = ef.Level()
		}
	}
	return ctx
}

func isInstantBreakBlock(tx *world.Tx, c Controllable, pos cube.Pos) bool {
	if tx == nil {
		return false
	}
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	if _, isAir := b.(block.Air); isAir {
		return false
	}
	if _, ok := b.(block.Breakable); !ok {
		return false
	}
	var held item.Stack
	var ctx block.BreakContext
	if c != nil {
		held, _ = c.HeldItems()
		ctx = breakContextFor(tx, c)
	}
	return block.BreakDuration(b, held, ctx) <= 50*time.Millisecond
}

func (s *Session) startShieldBlock(c Controllable, offhand bool) {
	s.blockingShield.Store(true)
	s.blockingOffhand.Store(offhand)
	if !c.Sneaking() {
		s.shieldForcedSneak.Store(true)
		c.StartSneaking()
	}
	s.ViewEntityState(c)
}

func (s *Session) stopShieldBlock(c Controllable) bool {
	if !s.blockingShield.Swap(false) {
		return false
	}
	s.blockingOffhand.Store(false)
	if s.shieldForcedSneak.Swap(false) && c != nil {
		c.StopSneaking()
	}
	if c != nil {
		s.ViewEntityState(c)
	}
	return true
}

func (s *Session) swapWithOffhand(c Controllable) {
	if c.Dead() || !c.GameMode().AllowsInteraction() {
		return
	}
	mainHand, offHand := c.HeldItems()
	if mainHand.LockMode() == item.LockInSlot || offHand.LockMode() == item.LockInSlot {
		return
	}
	s.stopShieldBlock(c)
	if s.inv != nil && s.offHand != nil {
		heldSlot := s.currentHeldSlotIndex()
		if !s.inv.Accepts(heldSlot, offHand) || !s.offHand.Accepts(0, mainHand) {
			s.ResyncInventory()
			return
		}
	}
	c.SetHeldItems(offHand, mainHand)
}

func cannotBreakInCreative(it world.Item) bool {
	switch it.(type) {
	case item.Sword, item.Mace, item.Trident:
		return true
	}
	return false
}

func (s *Session) withBreakingAt(pos cube.Pos, face cube.Face, fn func()) {
	s.setBreaking(pos, face)
	ex := s.extras()
	ex.swingingArm.Store(true)
	defer func() {
		ex.swingingArm.Store(false)
		s.clearBreaking()
	}()
	fn()
}

func isLoadedFire(tx *world.Tx, pos cube.Pos) bool {
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	_, isFire := b.(block.Fire)
	return isFire
}

func isLoadedAir(tx *world.Tx, pos cube.Pos) bool {
	b, loaded := tx.BlockLoaded(pos)
	if !loaded {
		return false
	}
	_, isAir := b.(block.Air)
	return isAir
}

func sameBlockRID(reg world.BlockRegistry, a, b world.Block) bool {
	if reg == nil {
		return false
	}
	return reg.BlockRuntimeID(a) == reg.BlockRuntimeID(b)
}

func isBlockPlaceableItem(it world.Item) bool {
	if it == nil {
		return false
	}
	if _, ok := it.(world.Block); ok {
		return true
	}
	_, ok := it.(item.UsableOnBlock)
	return ok
}

func (s *Session) handleStartDestroyBlock(pk *v777.PlayC2SPlayerActionPacket, tx *world.Tx, c Controllable, pos cube.Pos, face cube.Face) {
	if !c.CanReach(pos.Vec3Middle()) {
		if s.isBreaking() {
			s.clearBreaking()
			c.AbortBreaking()
		}
		s.ackBlockChange(pk.Sequence)
		return
	}
	if tx != nil && (isLoadedFire(tx, pos) || isLoadedFire(tx, pos.Side(face))) {
		ex := s.extras()
		ex.swingingArm.Store(true)
		defer ex.swingingArm.Store(false)
		s.clearBreaking()
		c.StartBreaking(pos, face)
		s.ackBlockChange(pk.Sequence)
		return
	}
	if c.GameMode().CreativeInventory() {
		held, _ := c.HeldItems()
		if cannotBreakInCreative(held.Item()) {
			s.clearBreaking()
			c.AbortBreaking()
		} else {
			s.withBreakingAt(pos, face, func() { c.DestroyBlock(pos) })
		}
		s.ackBlockChange(pk.Sequence)
		return
	}
	if isInstantBreakBlock(tx, c, pos) {
		s.withBreakingAt(pos, face, func() { c.DestroyBlock(pos) })
		s.ackBlockChange(pk.Sequence)
		return
	}
	if tx != nil && isLoadedAir(tx, pos) {
		s.clearBreaking()
		c.AbortBreaking()
		s.ackBlockChange(pk.Sequence)
		return
	}
	s.setBreaking(pos, face)
	ex := s.extras()
	ex.swingingArm.Store(true)
	defer ex.swingingArm.Store(false)
	c.StartBreaking(pos, face)
	s.ackBlockChange(pk.Sequence)
}

func (s *Session) handlePlayerAction(pk *v777.PlayC2SPlayerActionPacket, tx *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	pos := cube.Pos{int(pk.Pos.X), int(pk.Pos.Y), int(pk.Pos.Z)}
	face := cube.Face(max(0, min(pk.Direction, 5)))

	switch pk.Action {
	case v777.ActionStartDestroyBlock:
		s.handleStartDestroyBlock(pk, tx, c, pos, face)
	case v777.ActionChangeDestroyDir:
		if bpos, ok := s.breakingAt(); ok && pos == bpos {
			s.setBreaking(pos, face)
			ex := s.extras()
			ex.swingingArm.Store(true)
			defer ex.swingingArm.Store(false)
			c.StartBreaking(pos, face)
		}
		s.ackBlockChange(pk.Sequence)
	case v777.ActionAbortDestroyBlock:
		s.clearBreaking()
		c.AbortBreaking()
		s.ackBlockChange(pk.Sequence)
	case v777.ActionStopDestroyBlock:
		if !c.CanReach(pos.Vec3Middle()) {
			s.clearBreaking()
			c.AbortBreaking()
			s.ackBlockChange(pk.Sequence)
			return nil
		}
		s.withBreakingAt(pos, face, func() { c.FinishBreaking() })
		s.ackBlockChange(pk.Sequence)
	case v777.ActionDropItem:
		slot := s.currentHeldSlotIndex()
		_ = c.DropFromInventory(slot, 1)
	case v777.ActionDropAllItems:
		slot := s.currentHeldSlotIndex()
		count := 64
		if st := slotItemOrEmpty(s.inv, slot); !st.Empty() {
			count = st.Count()
		}
		_ = c.DropFromInventory(slot, count)
	case v777.ActionReleaseUseItem:
		if !s.stopShieldBlock(c) || c.UsingItem() {
			c.ReleaseItem()
		}
	case v777.ActionSwapItemWithOffhand:
		s.swapWithOffhand(c)
	case v777.ActionStab:
		ex := s.extras()
		ex.swingingArm.Store(true)
		defer ex.swingingArm.Store(false)
		c.PunchAir()
	}
	return nil
}

func (s *Session) resendHeldSlotIfNonEmpty(_ Controllable) {
	if s.inv == nil {
		return
	}
	slot := s.currentHeldSlotIndex()
	if held := slotItemOrEmpty(s.inv, slot); !held.Empty() {
		s.sendPlayerSlot(int16(36+slot), held)
	}
}

func (s *Session) handleUseItemOn(pk *v777.PlayC2SUseItemOnPacket, tx *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	if pk.Hand == v777.HandMain {
		pos := cube.Pos{int(pk.Hit.Pos.X), int(pk.Hit.Pos.Y), int(pk.Hit.Pos.Z)}
		if !c.CanReach(pos.Vec3Middle()) {
			s.resendHeldSlotIfNonEmpty(c)
			s.ackBlockChange(pk.Sequence)
			return nil
		}
		if !validCursorCoord(pk.Hit.CursorX) || !validCursorCoord(pk.Hit.CursorY) || !validCursorCoord(pk.Hit.CursorZ) {
			s.resendHeldSlotIfNonEmpty(c)
			s.ackBlockChange(pk.Sequence)
			return nil
		}
		face := cube.Face(max(0, min(pk.Hit.Direction, 5)))
		clickPos := mgl64.Vec3{float64(pk.Hit.CursorX), float64(pk.Hit.CursorY), float64(pk.Hit.CursorZ)}
		s.useItemOnMainHand(tx, c, pos, face, clickPos)
	} else if pk.Hand == v777.HandOff && !c.Dead() && c.GameMode().AllowsInteraction() && !c.UsingItem() {
		if _, offHand := c.HeldItems(); offHand.Item() != nil {
			if _, isShield := offHand.Item().(item.Shield); isShield {
				s.startShieldBlock(c, true)
			}
		}
	}
	s.ackBlockChange(pk.Sequence)
	return nil
}

func (s *Session) useItemOnMainHand(tx *world.Tx, c Controllable, pos cube.Pos, face cube.Face, clickPos mgl64.Vec3) {
	slot := s.currentHeldSlotIndex()
	beforeHeld := slotItemOrEmpty(s.inv, slot)
	sidePos := pos.Side(face)
	var beforePos, beforeSide world.Block
	var hasBeforePos, hasBeforeSide bool
	if tx != nil {
		beforePos, hasBeforePos = tx.BlockLoaded(pos)
		beforeSide, hasBeforeSide = tx.BlockLoaded(sidePos)
	}
	ex := s.extras()
	ex.placingBlock.Store(true)
	defer ex.placingBlock.Store(false)
	c.UseItemOnBlock(pos, face, clickPos)

	if c.GameMode().CreativeInventory() || beforeHeld.Empty() || !isBlockPlaceableItem(beforeHeld.Item()) {
		return
	}
	afterHeld := slotItemOrEmpty(s.inv, slot)
	if !beforeHeld.Equal(afterHeld) {
		return
	}
	s.sendPlayerSlot(int16(36+slot), afterHeld)
	if tx == nil {
		return
	}
	reg := s.blockRegistry()
	if hasBeforePos {
		if curPos, ok := tx.BlockLoaded(pos); ok && sameBlockRID(reg, beforePos, curPos) {
			s.ViewBlockUpdate(pos, curPos, 0)
		}
	}
	if hasBeforeSide {
		if curSide, ok := tx.BlockLoaded(sidePos); ok && sameBlockRID(reg, beforeSide, curSide) {
			s.ViewBlockUpdate(sidePos, curSide, 0)
		}
	}
}

func (s *Session) handleUseItem(pk *v777.PlayC2SUseItemPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	if !c.Dead() && c.GameMode().AllowsInteraction() {
		mainHand, offHand := c.HeldItems()
		switch pk.Hand {
		case v777.HandMain:
			if _, isShield := mainHand.Item().(item.Shield); isShield {
				s.startShieldBlock(c, false)
			} else {
				c.UseItem()
			}
		case v777.HandOff:
			if !c.UsingItem() {
				if _, isShield := offHand.Item().(item.Shield); isShield {
					s.startShieldBlock(c, true)
				}
			}
		}
	}
	s.ackBlockChange(pk.Sequence)
	return nil
}

func (s *Session) handlePunch(_ *v777.PlayC2SPunchPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	ex := s.extras()
	ex.swingingArm.Store(true)
	defer ex.swingingArm.Store(false)
	c.PunchAir()
	return nil
}

func (s *Session) handleAttack(pk *v777.PlayC2SAttackPacket, tx *world.Tx, c Controllable) error {
	if c == nil || tx == nil || pk.EntityID == selfEntityID {
		return nil
	}
	if pos, ok := s.lookupVirtualItemFrame(pk.EntityID); ok {
		if !c.Dead() && c.GameMode().AllowsInteraction() && c.CanReach(pos.Vec3Middle()) {
			if frame, ok := tx.Block(pos).(block.ItemFrame); ok {
				if !frame.Item.Empty() {
					c.StartBreaking(pos, frame.Facing.Opposite())
					c.AbortBreaking()
				} else {
					c.DestroyBlock(pos)
				}
			}
		}
		return nil
	}
	if ent, ok := s.resolveEntity(pk.EntityID, tx); ok && ent.H() != c.H() {
		c.AttackEntity(ent)
	}
	return nil
}

func (s *Session) handleInteract(pk *v777.PlayC2SInteractPacket, tx *world.Tx, c Controllable) error {
	if c == nil || tx == nil || pk.Hand != v777.HandMain || pk.EntityID == selfEntityID {
		return nil
	}
	if pos, ok := s.lookupVirtualItemFrame(pk.EntityID); ok {
		if c.CanReach(pos.Vec3Middle()) {
			c.UseItemOnBlock(pos, cube.FaceUp, mgl64.Vec3{0.5, 0.5, 0.5})
		}
		return nil
	}
	if ent, ok := s.resolveEntity(pk.EntityID, tx); ok && ent.H() != c.H() {
		c.UseItemOnEntity(ent)
	}
	return nil
}

func (s *Session) handlePickItemFromBlock(pk *v777.PlayC2SPickItemFromBlockPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	c.PickBlock(cube.Pos{int(pk.Pos.X), int(pk.Pos.Y), int(pk.Pos.Z)})
	return nil
}

func (s *Session) handlePickItemFromEntity(pk *v777.PlayC2SPickItemFromEntityPacket, tx *world.Tx, c Controllable) error {
	if c == nil || tx == nil {
		return nil
	}
	if pos, ok := s.lookupVirtualItemFrame(pk.EntityID); ok {
		c.PickBlock(pos)
		return nil
	}
	if _, ok := s.resolveEntity(pk.EntityID, tx); ok {
		return nil
	}
	return nil
}

func (s *Session) handleSignUpdate(pk *v777.PlayC2SSignUpdatePacket, tx *world.Tx, c Controllable) error {
	if c == nil || tx == nil {
		return nil
	}
	if pk.Slot != v777.SignSlotFront && pk.Slot != v777.SignSlotBack {
		return nil
	}
	pos := cube.Pos{int(pk.Pos.X), int(pk.Pos.Y), int(pk.Pos.Z)}
	if !c.CanReach(pos.Vec3Middle()) {
		return nil
	}
	edited := strings.Join(pk.Lines[:], "\n")
	var curFront, curBack string
	var hanging bool
	switch b := tx.Block(pos).(type) {
	case block.Sign:
		curFront, curBack = b.Front.Text, b.Back.Text
	case block.HangingSign:
		hanging = true
		curFront, curBack = b.Front.Text, b.Back.Text
	default:
		return nil
	}
	if pk.Slot == v777.SignSlotBack {
		_ = c.EditSign(pos, hanging, curFront, edited)
	} else {
		_ = c.EditSign(pos, hanging, edited, curBack)
	}
	return nil
}

func (s *Session) handleEditBook(pk *v777.PlayC2SEditBookPacket, _ *world.Tx, c Controllable) error {
	if c == nil || c.Dead() || !c.GameMode().AllowsInteraction() {
		return nil
	}
	slot := int(pk.Slot)
	if (slot < 0 || slot > 35) && slot != 40 {
		return nil
	}
	if len(pk.Pages) > item.MaxBookPages {
		return nil
	}
	for _, page := range pk.Pages {
		if len(page) > item.MaxBookPageLength || !utf8.ValidString(page) {
			return nil
		}
	}
	if pk.Title.Set && pk.Title.Val != "" && !item.ValidText(pk.Title.Val, item.MaxBookTitleLength) {
		return nil
	}
	if slot == 40 {
		s.editOffhandBook(pk, c)
		return nil
	}
	if s.inv == nil {
		return nil
	}
	st, err := s.inv.Item(slot)
	if err != nil {
		return nil
	}
	book, ok := st.Item().(item.BookAndQuill)
	if !ok {
		return nil
	}
	for p := len(book.Pages) - 1; p >= len(pk.Pages); p-- {
		if err := c.EditBook(slot, item.BookEdit{
			Action: item.BookDeletePage,
			Page:   p,
		}); err != nil {
			return nil
		}
	}
	for i, page := range pk.Pages {
		if err := c.EditBook(slot, item.BookEdit{
			Action: item.BookReplacePage,
			Page:   i,
			Text:   page,
		}); err != nil {
			return nil
		}
	}
	if pk.Title.Set && pk.Title.Val != "" {
		_ = c.EditBook(slot, item.BookEdit{
			Action: item.BookSign,
			Title:  pk.Title.Val,
		})
	}
	return nil
}

func (s *Session) editOffhandBook(pk *v777.PlayC2SEditBookPacket, c Controllable) {
	if c.Dead() || !c.GameMode().AllowsInteraction() {
		return
	}
	mainSt, offSt := c.HeldItems()
	book, ok := offSt.Item().(item.BookAndQuill)
	if !ok || len(pk.Pages) > item.MaxBookPages {
		return
	}
	if pk.Title.Set && pk.Title.Val != "" && !item.ValidText(pk.Title.Val, item.MaxBookTitleLength) {
		return
	}
	for p := len(book.Pages) - 1; p >= len(pk.Pages); p-- {
		book = book.DeletePage(p)
	}
	for i, page := range pk.Pages {
		if len(page) > item.MaxBookPageLength || !utf8.ValidString(page) {
			return
		}
		book = book.SetPage(i, page)
	}
	if pk.Title.Set && pk.Title.Val != "" {
		offSt = offSt.WithItem(item.WrittenBook{
			Title:      pk.Title.Val,
			Author:     c.Name(),
			Pages:      book.Pages,
			Generation: item.OriginalGeneration(),
		})
	} else {
		offSt = offSt.WithItem(book)
	}
	c.SetHeldItems(mainSt, offSt)
}

func (s *Session) ackBlockChange(seq int32) {
	if seq <= 0 {
		return
	}
	if s.isBatching() {
		for {
			cur := s.blockAckSeq.Load()
			if seq <= cur {
				return
			}
			if s.blockAckSeq.CompareAndSwap(cur, seq) {
				return
			}
		}
	}
	s.writePacket(&v777.PlayS2CBlockChangedAckPacket{Sequence: seq})
}

func (s *Session) currentHeldSlotIndex() int {
	if p := s.heldSlot.Load(); p != nil && *p <= 8 {
		return int(*p)
	}
	return 0
}

func (s *Session) resolveEntity(id int32, tx *world.Tx) (world.Entity, bool) {
	s.entityMu.RLock()
	h := s.entities[id]
	s.entityMu.RUnlock()
	if h == nil {
		return nil, false
	}
	return h.Entity(tx)
}
