package session

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/protocol/java/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func newRawPacketSession(t *testing.T, decodeFn func(id int32, body []byte) v777.Packet) (*Session, *packetCapture) {
	t.Helper()
	srvConn, cliConn := net.Pipe()
	sConn := java.NewConn(srvConn)
	cConn := java.NewConn(cliConn)
	cap := &packetCapture{}

	s := New(sConn, Config{MaxChunkRadius: 8}, Options{
		Identity: client.Identity{Name: "Tester", UUID: uuid.New()},
		Protocol: versions.Model(),
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			id, body, err := cConn.ReadPacket()
			if err != nil {
				return
			}
			pk := decodeFn(id, body)
			if pk != nil {
				cap.mu.Lock()
				cap.packets = append(cap.packets, pk)
				cap.mu.Unlock()
			}
		}
	}()

	t.Cleanup(func() {
		s.CloseConnection()
		_ = cConn.Close()
		<-done
		s.clearTrackedPositions()
	})
	return s, cap
}

func TestCrossbowChargedProjectilesRoundTripAndSounds(t *testing.T) {
	data := javadata.Latest()

	// Encode and decode charged crossbow round-trip.
	charged := item.NewStack(item.Crossbow{Item: item.NewStack(item.Arrow{}, 1)}, 1)
	wire := encodeItemStack(data, charged)
	if wire.Count != 1 || wire.ItemID <= 0 {
		t.Fatalf("encoded crossbow = %+v, want count=1 and valid ItemID", wire)
	}
	wantCID, ok := data.DataComponentTypeID("minecraft:charged_projectiles")
	if !ok {
		wantCID = v777.ComponentChargedProjectiles
	}
	found := false
	for _, c := range wire.Patch.Added {
		if c.TypeID == wantCID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("encoded crossbow missing minecraft:charged_projectiles component (typeID=%d)", wantCID)
	}

	decoded := decodeItemStack(data, wire)
	cb, ok := decoded.Item().(item.Crossbow)
	if !ok {
		t.Fatalf("decoded item = %T, want item.Crossbow", decoded.Item())
	}
	if cb.Item.Empty() {
		t.Fatal("decoded crossbow lost charged projectile")
	}
	if _, isArrow := cb.Item.Item().(item.Arrow); !isArrow {
		t.Fatalf("decoded charged projectile = %T, want item.Arrow", cb.Item.Item())
	}

	// Sound mappings for all CrossbowLoad stages + quick charge.
	cases := []struct {
		name    string
		snd     sound.CrossbowLoad
		wantID  string
		wantSrc int32
	}{
		{"start", sound.CrossbowLoad{Stage: sound.CrossbowLoadingStart}, "minecraft:item.crossbow.loading_start", v777.SoundSourcePlayers},
		{"start_qc", sound.CrossbowLoad{Stage: sound.CrossbowLoadingStart, QuickCharge: true}, "minecraft:item.crossbow.quick_charge_1", v777.SoundSourcePlayers},
		{"middle", sound.CrossbowLoad{Stage: sound.CrossbowLoadingMiddle}, "minecraft:item.crossbow.loading_middle", v777.SoundSourcePlayers},
		{"end", sound.CrossbowLoad{Stage: sound.CrossbowLoadingEnd}, "minecraft:item.crossbow.loading_end", v777.SoundSourcePlayers},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotName, gotSrc := mapTypedEventSoundName(tc.snd)
			if gotName != tc.wantID || gotSrc != tc.wantSrc {
				t.Fatalf("mapTypedEventSoundName(%+v) = (%q, %d), want (%q, %d)", tc.snd, gotName, gotSrc, tc.wantID, tc.wantSrc)
			}
			if _, _, _, ok := data.ResolveSoundEvent(gotName); !ok {
				t.Fatalf("sound event %q did not resolve in javadata.Latest()", gotName)
			}
		})
	}
}

func TestSulfurCubeAndEyeOfEnderMetadata(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newTestSession(t)

	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}

		// Unprimed sulfur cube.
		sc := tx.AddEntity(entity.NewSulfurCube(opts)).(*entity.SulfurCube)
		sc.SetFromBucket(true)
		entries := s.buildEntityMetadata(sc)
		if e, ok := findMetaEntry(entries, 16); !ok || e.Serializer != v777.SerBoolean || e.Value != sc.Baby() {
			t.Fatalf("sulfur cube index 16 = (%+v, %v), want SerBoolean %v", e, ok, sc.Baby())
		}
		if e, ok := findMetaEntry(entries, 17); !ok || e.Serializer != v777.SerBoolean || e.Value != false {
			t.Fatalf("sulfur cube index 17 = (%+v, %v), want SerBoolean false", e, ok)
		}
		if e, ok := findMetaEntry(entries, 18); !ok || e.Serializer != v777.SerInt || e.Value != int32(sc.Size()) {
			t.Fatalf("sulfur cube index 18 = (%+v, %v), want SerInt %d", e, ok, sc.Size())
		}
		if e, ok := findMetaEntry(entries, 19); !ok || e.Serializer != v777.SerInt || e.Value != int32(-1) {
			t.Fatalf("unprimed sulfur cube index 19 = (%+v, %v), want SerInt -1", e, ok)
		}
		if e, ok := findMetaEntry(entries, 20); !ok || e.Serializer != v777.SerBoolean || e.Value != true {
			t.Fatalf("sulfur cube index 20 = (%+v, %v), want SerBoolean true", e, ok)
		}

		// Primed sulfur cube.
		if !sc.EquipItem(item.NewStack(block.TNT{}, 1)) {
			t.Fatal("failed to equip TNT into sulfur cube")
		}
		if !sc.Prime() {
			t.Fatal("failed to prime sulfur cube")
		}
		wantFuse := int32(sc.MaxFuse())
		if wantFuse < 0 {
			t.Fatalf("primed sulfur cube MaxFuse() = %d, want >= 0", wantFuse)
		}
		entries = s.buildEntityMetadata(sc)
		if e, ok := findMetaEntry(entries, 19); !ok || e.Serializer != v777.SerInt || e.Value != wantFuse {
			t.Fatalf("primed sulfur cube index 19 = (%+v, %v), want SerInt %d", e, ok, wantFuse)
		}

		// Eye of ender metadata.
		eye := tx.AddEntity(entity.NewEyeOfEnder(tx, opts, mgl64.Vec3{100, 64, 100}))
		entries = s.buildEntityMetadata(eye)
		e, ok := findMetaEntry(entries, 8)
		if !ok || e.Serializer != v777.SerItemStack {
			t.Fatalf("eye of ender index 8 = (%+v, %v), want SerItemStack", e, ok)
		}
		st, ok := e.Value.(v777.ItemStack)
		if !ok || st.Count != 1 {
			t.Fatalf("eye of ender index 8 stack = %#v, want count=1", e.Value)
		}
		name, ok := s.table().ItemName(st.ItemID)
		if !ok || name != "minecraft:ender_eye" {
			t.Fatalf("eye of ender item name = (%q, %v), want minecraft:ender_eye", name, ok)
		}
	})
}

type crafterSlotStateControllable struct {
	stubControllable
	calls []struct {
		pos      cube.Pos
		slot     int
		disabled bool
	}
}

func (c *crafterSlotStateControllable) SetCrafterSlotDisabled(pos cube.Pos, slot int, disabled bool) error {
	c.calls = append(c.calls, struct {
		pos      cube.Pos
		slot     int
		disabled bool
	}{pos: pos, slot: slot, disabled: disabled})
	return nil
}

func TestCrafterSlotStateChangedPolarity(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	s := newTestSession(t)
	c := &crafterSlotStateControllable{}
	pos := cube.Pos{4, 64, 4}

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, block.NewCrafter(), nil)
		m := menu.OpenBlock(tx, pos, s, nil)
		if m == nil {
			t.Fatal("failed to open crafter menu")
		}
		s.menu.Store(m)
		s.menuMu.Lock()
		s.menuContainerID = 7
		s.menuMu.Unlock()

		// Java NewState=false means slot disabled -> disabled=true.
		_ = s.handleContainerSlotStateChanged(&v777.PlayC2SContainerSlotStateChangedPacket{
			ContainerID: 7, SlotID: 2, NewState: false,
		}, tx, c)
		// Java NewState=true means slot enabled -> disabled=false.
		_ = s.handleContainerSlotStateChanged(&v777.PlayC2SContainerSlotStateChangedPacket{
			ContainerID: 7, SlotID: 2, NewState: true,
		}, tx, c)
	})

	if len(c.calls) != 2 {
		t.Fatalf("got %d SetCrafterSlotDisabled calls, want 2", len(c.calls))
	}
	if !c.calls[0].disabled || c.calls[0].slot != 2 || c.calls[0].pos != pos {
		t.Fatalf("call[0] = %+v, want disabled=true slot=2 pos=%v", c.calls[0], pos)
	}
	if c.calls[1].disabled || c.calls[1].slot != 2 || c.calls[1].pos != pos {
		t.Fatalf("call[1] = %+v, want disabled=false slot=2 pos=%v", c.calls[1], pos)
	}
}

func TestForbiddenCreativeClearsCursorAndEqualSlotNoOp(t *testing.T) {
	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		r := java.NewReader(body)
		switch id {
		case v777.PlayS2CSetCursorItem:
			pk := new(v777.PlayS2CSetCursorItemPacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		case v777.PlayS2CContainerSetSlot:
			pk := new(v777.PlayS2CContainerSetSlotPacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		case v777.PlayS2CSound:
			pk := new(v777.PlayS2CSoundPacket)
			pk.Decode(r)
			if r.Err() == nil {
				return pk
			}
		}
		return nil
	})
	_, _, w, c := newBundleTestEnv(t, world.GameModeCreative)
	c.s = s
	s.inv, s.offHand, s.armour, s.ui = c.inv, c.offHand, c.armour, c.ui

	spectralID, ok := s.table().ItemID("minecraft:spectral_arrow")
	if !ok {
		t.Fatal("missing minecraft:spectral_arrow item ID")
	}

	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		// Forbidden creative item must clear cursor via PlayS2CSetCursorItemPacket.
		_ = s.handleSetCreativeModeSlot(&v777.PlayC2SSetCreativeModeSlotPacket{
			SlotNum: 36,
			Item:    v777.ItemStack{Count: 1, ItemID: spectralID},
		}, tx, c)
	})
	s.flushPendingNow(t)
	var sawEmptyCursor bool
	for _, pk := range pkts.drain() {
		if cur, ok := pk.(*v777.PlayS2CSetCursorItemPacket); ok && cur.Contents.Count == 0 {
			sawEmptyCursor = true
		}
	}
	if !sawEmptyCursor {
		t.Fatal("forbidden creative item did not send empty PlayS2CSetCursorItemPacket")
	}

	// applyCreativeSlot with equal item must not destroy/re-move (no menu changes).
	helmet := item.NewStack(item.Helmet{Tier: item.ArmourTierDiamond{}}, 1)
	wireHelmet := encodeItemStack(s.table(), helmet)
	_ = s.armour.Inventory().SetItem(0, helmet)
	<-w.Exec(func(tx *world.Tx) {
		c.tx = tx
		b := c.BeginMenu(s.nameMenuSlot)
		dst := menu.Slot{Inv: s.armour.Inventory(), Index: 0}
		if err := s.applyCreativeSlot(b, 5, dst, wireHelmet, helmet); err != nil {
			t.Fatalf("applyCreativeSlot: %v", err)
		}
		if got := len(b.Changes()); got != 0 {
			t.Fatalf("applyCreativeSlot on equal stack emitted %d menu changes, want 0", got)
		}
		b.Rollback()
	})
}

type equipUseItemControllable struct {
	stubControllable
	held    item.Stack
	useItem func()
}

func (c *equipUseItemControllable) HeldItems() (item.Stack, item.Stack) { return c.held, item.Stack{} }
func (c *equipUseItemControllable) UseItem() {
	if c.useItem != nil {
		c.useItem()
	}
}

func TestEquipItemSelfEchoSuppression(t *testing.T) {
	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		if id != v777.PlayS2CSound {
			return nil
		}
		pk := new(v777.PlayS2CSoundPacket)
		r := java.NewReader(body)
		pk.Decode(r)
		if r.Err() != nil {
			return nil
		}
		return pk
	})
	s.teleportMu.Lock()
	s.lastPos = mgl64.Vec3{10, 64, 10}
	s.teleportMu.Unlock()

	equipSnd := sound.EquipItem{Item: item.Helmet{Tier: item.ArmourTierIron{}}}
	wantID, _, _, ok := s.table().ResolveSoundEvent("minecraft:item.armor.equip_iron")
	if !ok {
		t.Fatal("missing minecraft:item.armor.equip_iron sound event")
	}

	// 1. RMB armor equip via handleUseItem MUST play sound.EquipItem (not suppressed).
	ctrl := &equipUseItemControllable{
		held: item.NewStack(item.Helmet{Tier: item.ArmourTierIron{}}, 1),
		useItem: func() {
			s.emitSoundPacket(equipSnd, mgl64.Vec3{10, 64, 10})
		},
	}
	if err := s.handleUseItem(&v777.PlayC2SUseItemPacket{Hand: v777.HandMain}, nil, ctrl); err != nil {
		t.Fatalf("handleUseItem err: %v", err)
	}

	// 2. Inventory-click equip window (lastSelfEquipNano) suppresses self-echo near self.
	s.extras().lastSelfEquipNano.Store(time.Now().UnixNano())
	s.emitSoundPacket(equipSnd, mgl64.Vec3{11, 64, 10})

	// 3. Allowed when distant (> 4 blocks) even inside 250ms window.
	s.emitSoundPacket(equipSnd, mgl64.Vec3{20, 64, 10})

	// 4. Allowed near self once self-equip window expired.
	s.extras().lastSelfEquipNano.Store(time.Now().Add(-500 * time.Millisecond).UnixNano())
	s.emitSoundPacket(equipSnd, mgl64.Vec3{10, 64, 10})

	s.flushPendingNow(t)
	got := pkts.drain()
	if len(got) != 3 {
		t.Fatalf("got %d sound packets, want 3 (RMB useItem + distant + expired window)", len(got))
	}
	for i, pk := range got {
		sp, ok := pk.(*v777.PlayS2CSoundPacket)
		if !ok || sp.Sound.ID != wantID {
			t.Fatalf("packet[%d] = %+v, want PlayS2CSoundPacket with ID=%d", i, pk, wantID)
		}
	}
}

func TestPaintingAndRespawnAnchorSoundMappings(t *testing.T) {
	data := javadata.Latest()
	cases := []struct {
		name    string
		snd     world.Sound
		wantID  string
		wantSrc int32
	}{
		{"hanging_place", sound.HangingPlace{}, "minecraft:entity.painting.place", v777.SoundSourceBlocks},
		{"hanging_break", sound.HangingBreak{}, "minecraft:entity.painting.break", v777.SoundSourceBlocks},
		{"anchor_charge", sound.RespawnAnchorCharge{Charge: 1}, "minecraft:block.respawn_anchor.charge", v777.SoundSourceBlocks},
		{"anchor_deplete", sound.RespawnAnchorDeplete{Charge: 1}, "minecraft:block.respawn_anchor.deplete", v777.SoundSourceBlocks},
		{"anchor_ambient", sound.RespawnAnchorAmbient{Charge: 1}, "minecraft:block.respawn_anchor.ambient", v777.SoundSourceBlocks},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotName, gotSrc := mapTypedBlockSoundName(tc.snd)
			if gotName != tc.wantID || gotSrc != tc.wantSrc {
				t.Fatalf("mapTypedBlockSoundName(%T) = (%q, %d), want (%q, %d)", tc.snd, gotName, gotSrc, tc.wantID, tc.wantSrc)
			}
			if _, _, _, ok := data.ResolveSoundEvent(gotName); !ok {
				t.Fatalf("sound event %q did not resolve in javadata.Latest()", gotName)
			}
		})
	}
}

func TestAttackNodamageSuppressedDuringSwingOrBreak(t *testing.T) {
	s, pkts := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		if id != v777.PlayS2CSound {
			return nil
		}
		pk := new(v777.PlayS2CSoundPacket)
		r := java.NewReader(body)
		pk.Decode(r)
		if r.Err() != nil {
			return nil
		}
		return pk
	})
	pos := mgl64.Vec3{0, 64, 0}

	// Suppressed during swingingArm.
	s.extras().swingingArm.Store(true)
	s.emitSoundPacket(sound.Attack{Damage: false}, pos)
	// Damage attack still plays even during swingingArm.
	s.emitSoundPacket(sound.Attack{Damage: true}, pos)
	s.extras().swingingArm.Store(false)

	// Suppressed during breaking.
	s.setBreaking(cube.Pos{}, cube.FaceUp)
	s.emitSoundPacket(sound.Attack{Damage: false}, pos)
	s.clearBreaking()

	// Non-swinging, non-breaking nodamage attack plays.
	s.emitSoundPacket(sound.Attack{Damage: false}, pos)

	s.flushPendingNow(t)
	got := pkts.drain()
	if len(got) != 2 {
		t.Fatalf("got %d attack sound packets, want 2 (damage during swing + nodamage outside swing/break)", len(got))
	}
}

func TestBellRingActionUsesRingDirection(t *testing.T) {
	var (
		mu  sync.Mutex
		got []*v777.PlayS2CBlockEventPacket
	)
	s, _ := newRawPacketSession(t, func(id int32, body []byte) v777.Packet {
		if id != v777.PlayS2CBlockEvent {
			return nil
		}
		pk := new(v777.PlayS2CBlockEventPacket)
		r := java.NewReader(body)
		pk.Decode(r)
		if r.Err() == nil {
			mu.Lock()
			got = append(got, pk)
			mu.Unlock()
		}
		return pk
	})

	faces := []cube.Face{cube.FaceNorth, cube.FaceSouth, cube.FaceEast, cube.FaceWest}
	pos := cube.Pos{3, 65, 3}
	for _, f := range faces {
		b := block.Bell{Facing: f.Direction()}
		s.ViewBlockAction(pos, block.BellRingAction{Bell: b})
	}
	s.flushPendingNow(t)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= len(faces) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != len(faces) {
		t.Fatalf("got %d BlockEvent packets, want %d", len(got), len(faces))
	}
	for i, f := range faces {
		wantB1 := javaFaceOrdinal(f)
		if got[i].B0 != 1 || got[i].B1 != wantB1 {
			t.Fatalf("face %v: got B0=%d B1=%d, want B0=1 B1=%d", f, got[i].B0, got[i].B1, wantB1)
		}
	}
}
