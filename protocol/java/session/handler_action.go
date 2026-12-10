package session

import (
	"strings"
	"unicode/utf8"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func (s *Session) handlePlayerAction(pk *v777.PlayC2SPlayerActionPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	pos := cube.Pos{int(pk.Pos.X), int(pk.Pos.Y), int(pk.Pos.Z)}
	face := cube.Face(min(pk.Direction, 5))

	switch pk.Action {
	case v777.ActionStartDestroyBlock:
		s.breaking = true
		s.breakingPos = pos
		s.breakingFace = face
		c.StartBreaking(pos, face)
		s.ackBlockChange(pk.Sequence)
	case v777.ActionAbortDestroyBlock:
		s.breaking = false
		c.AbortBreaking()
		s.ackBlockChange(pk.Sequence)
	case v777.ActionStopDestroyBlock:
		s.breaking = false
		c.FinishBreaking()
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
		c.ReleaseItem()
	case v777.ActionSwapItemWithOffhand:
		mainHand, offHand := c.HeldItems()
		c.SetHeldItems(offHand, mainHand)
	}
	return nil
}

func (s *Session) handleUseItemOn(pk *v777.PlayC2SUseItemOnPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	if pk.Hand == v777.HandMain {
		pos := cube.Pos{int(pk.Hit.Pos.X), int(pk.Hit.Pos.Y), int(pk.Hit.Pos.Z)}
		face := cube.Face(max(0, min(pk.Hit.Direction, 5)))
		clickPos := mgl64.Vec3{float64(pk.Hit.CursorX), float64(pk.Hit.CursorY), float64(pk.Hit.CursorZ)}
		c.UseItemOnBlock(pos, face, clickPos)
	}
	s.ackBlockChange(pk.Sequence)
	return nil
}

func (s *Session) handleUseItem(pk *v777.PlayC2SUseItemPacket, _ *world.Tx, c Controllable) error {
	if c == nil {
		return nil
	}
	if pk.Hand == v777.HandMain {
		c.UseItem()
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
	if ent, ok := s.resolveEntity(pk.EntityID, tx); ok && ent.H() != c.H() {
		c.AttackEntity(ent)
	}
	return nil
}

func (s *Session) handleInteract(pk *v777.PlayC2SInteractPacket, tx *world.Tx, c Controllable) error {
	if c == nil || tx == nil || pk.Hand != v777.HandMain || pk.EntityID == selfEntityID {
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
	if _, ok := s.resolveEntity(pk.EntityID, tx); ok {
		return nil
	}
	return nil
}

func (s *Session) handleSignUpdate(pk *v777.PlayC2SSignUpdatePacket, tx *world.Tx, c Controllable) error {
	if c == nil || tx == nil {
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
	if c == nil {
		return nil
	}
	slot := int(pk.Slot)
	if slot == 40 {
		s.editOffhandBook(pk, c)
		return nil
	}
	if s.inv != nil {
		if st, err := s.inv.Item(slot); err == nil {
			if book, ok := st.Item().(item.BookAndQuill); ok {
				for p := len(book.Pages) - 1; p >= len(pk.Pages); p-- {
					_ = c.EditBook(slot, item.BookEdit{
						Action: item.BookDeletePage,
						Page:   p,
					})
				}
			}
		}
	}
	for i, page := range pk.Pages {
		_ = c.EditBook(slot, item.BookEdit{
			Action: item.BookReplacePage,
			Page:   i,
			Text:   page,
		})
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
	mainSt, offSt := c.HeldItems()
	book, ok := offSt.Item().(item.BookAndQuill)
	if !ok || len(pk.Pages) > item.MaxBookPages {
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
		if !item.ValidText(pk.Title.Val, item.MaxBookTitleLength) {
			return
		}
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
