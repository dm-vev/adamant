package session

import (
	"net"
	"testing"
	"time"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

type stubNamedEntityType struct {
	id string
}

func (t stubNamedEntityType) Open(*world.Tx, *world.EntityHandle, *world.EntityData) world.Entity {
	return nil
}
func (t stubNamedEntityType) EncodeEntity() string                        { return t.id }
func (t stubNamedEntityType) BBox(world.Entity) cube.BBox                 { return cube.BBox{} }
func (t stubNamedEntityType) DecodeNBT(map[string]any, *world.EntityData) {}
func (t stubNamedEntityType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type stubLivingEntity struct {
	h          *world.EntityHandle
	pos        mgl64.Vec3
	aggressive bool
	usingItem  bool
	usingOff   bool
}

func (e *stubLivingEntity) H() *world.EntityHandle                           { return e.h }
func (e *stubLivingEntity) Position() mgl64.Vec3                             { return e.pos }
func (e *stubLivingEntity) Rotation() cube.Rotation                          { return cube.Rotation{} }
func (e *stubLivingEntity) Health() float64                                  { return 20 }
func (e *stubLivingEntity) MaxHealth() float64                               { return 20 }
func (e *stubLivingEntity) SetMaxHealth(float64)                             {}
func (e *stubLivingEntity) Dead() bool                                       { return false }
func (e *stubLivingEntity) Effects() []effect.Effect                         { return nil }
func (e *stubLivingEntity) Aggressive() bool                                 { return e.aggressive }
func (e *stubLivingEntity) UsingItem() bool                                  { return e.usingItem }
func (e *stubLivingEntity) UsingOffHand() bool                               { return e.usingOff }
func (e *stubLivingEntity) Hurt(float64, world.DamageSource) (float64, bool) { return 0, false }
func (e *stubLivingEntity) Heal(float64, world.HealingSource) float64        { return 0 }
func (e *stubLivingEntity) KnockBack(mgl64.Vec3, float64, float64)           {}
func (e *stubLivingEntity) Velocity() mgl64.Vec3                             { return mgl64.Vec3{} }
func (e *stubLivingEntity) SetVelocity(mgl64.Vec3)                           {}
func (e *stubLivingEntity) AddEffect(effect.Effect)                          {}
func (e *stubLivingEntity) RemoveEffect(effect.Type)                         {}
func (e *stubLivingEntity) Speed() float64                                   { return 0.1 }
func (e *stubLivingEntity) SetSpeed(float64)                                 {}
func (e *stubLivingEntity) Close() error                                     { return nil }

type stubConfig struct{}

func (stubConfig) Apply(*world.EntityData) {}

func newStubHandle(id string) *world.EntityHandle {
	return world.EntitySpawnOpts{}.New(stubNamedEntityType{id: id}, stubConfig{})
}

type countingWriteConn struct {
	net.Conn
	writes int
}

func (c *countingWriteConn) Write(p []byte) (int, error) {
	c.writes++
	return c.Conn.Write(p)
}

func waitForPackets(t *testing.T, cap *packetCapture, n int) []v777.Packet {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cap.mu.Lock()
		got := len(cap.packets)
		cap.mu.Unlock()
		if got >= n {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cap.mu.Lock()
	defer cap.mu.Unlock()
	out := make([]v777.Packet, len(cap.packets))
	copy(out, cap.packets)
	return out
}

func findMetaEntry(entries []v777.EntityDataEntry, idx uint8) (v777.EntityDataEntry, bool) {
	for _, e := range entries {
		if e.Index == idx {
			return e, true
		}
	}
	return v777.EntityDataEntry{}, false
}

func TestPaintingVariantNameAndDirection(t *testing.T) {
	for _, tc := range []struct {
		motive string
		want   string
	}{
		{"Kebab", "minecraft:kebab"},
		{"Aztec2", "minecraft:aztec2"},
		{"SkullAndRoses", "minecraft:skull_and_roses"},
		{"BurningSkull", "minecraft:burning_skull"},
		{"DonkeyKong", "minecraft:donkey_kong"},
		{"prairie_ride", "minecraft:prairie_ride"},
		{"", "minecraft:kebab"},
	} {
		if got := paintingVariantName(tc.motive); got != tc.want {
			t.Errorf("paintingVariantName(%q) = %q, want %q", tc.motive, got, tc.want)
		}
	}
	for _, tc := range []struct {
		dir  cube.Direction
		want int32
	}{
		{cube.North, 2},
		{cube.South, 3},
		{cube.West, 4},
		{cube.East, 5},
	} {
		if got := javaHorizontalDirection(tc.dir); got != tc.want {
			t.Errorf("javaHorizontalDirection(%v) = %d, want %d", tc.dir, got, tc.want)
		}
	}
	s := newTestSession(t)
	entries := appendPaintingMetadata(s.table(), nil, nil)
	dirEntry, ok := findMetaEntry(entries, 8)
	if !ok || dirEntry.Serializer != v777.SerDirection || dirEntry.Value.(int32) != 3 {
		t.Fatalf("painting dir entry = %+v, %v; want index=8 SerDirection val=3", dirEntry, ok)
	}
	varEntry, ok := findMetaEntry(entries, 9)
	wantKebab, _ := s.table().RegistryID("painting_variant", "minecraft:kebab")
	if !ok || varEntry.Serializer != v777.SerPaintingVariant {
		t.Fatalf("painting variant entry = %+v, %v", varEntry, ok)
	}
	if pv, ok := varEntry.Value.(v777.PaintingVariantHolder); !ok || pv.ID != wantKebab {
		t.Fatalf("painting variant holder = %+v, want ID=%d", varEntry.Value, wantKebab)
	}
}

func TestPaintingEntitySpawnAndMetadata(t *testing.T) {
	s := newTestSession(t)
	w := world.Config{}.New()
	defer w.Close()

	var p *entity.Painting
	var spawnData int32
	var entries []v777.EntityDataEntry
	<-w.Exec(func(tx *world.Tx) {
		h := entity.NewPainting(world.EntitySpawnOpts{}, cube.Pos{0, 64, 0}, cube.North, entity.PaintingMotive{Name: "SkullAndRoses", Width: 2, Height: 2})
		added := tx.AddEntity(h)
		p = added.(*entity.Painting)
		spawnData = s.entitySpawnData(p)
		entries = s.buildEntityMetadata(p)
	})
	if spawnData != 2 {
		t.Fatalf("entitySpawnData(north painting) = %d, want 2", spawnData)
	}
	dirEntry, ok := findMetaEntry(entries, 8)
	if !ok || dirEntry.Serializer != v777.SerDirection || dirEntry.Value.(int32) != 2 {
		t.Fatalf("painting dir metadata = %+v, %v; want index=8 val=2", dirEntry, ok)
	}
	wantID, ok := s.table().RegistryID("painting_variant", "minecraft:skull_and_roses")
	if !ok {
		t.Fatal("minecraft:skull_and_roses missing from painting_variant registry")
	}
	varEntry, ok := findMetaEntry(entries, 9)
	if !ok || varEntry.Serializer != v777.SerPaintingVariant || varEntry.Value.(v777.PaintingVariantHolder).ID != wantID {
		t.Fatalf("painting variant metadata = %+v, want ID=%d", varEntry, wantID)
	}
}

func TestSkeletonAggressiveWitchDrinkingAndOffhandHandStates(t *testing.T) {
	s := newTestSession(t)

	// Skeleton aggressive sets mobFlags 0x04.
	skH := newStubHandle("minecraft:skeleton")
	sk := &stubLivingEntity{h: skH, aggressive: true}
	skEntries := appendMobMetadata(s.table(), nil, nil, sk)
	mobFlags, ok := findMetaEntry(skEntries, 15)
	if !ok || mobFlags.Value.(byte)&0x04 == 0 {
		t.Fatalf("skeleton mobFlags = %+v, want 0x04 set", mobFlags)
	}

	// Witch metadata: index 16 celebrating=false, index 17 drinking=UsingItem().
	wiH := newStubHandle("minecraft:witch")
	wi := &stubLivingEntity{h: wiH, usingItem: true}
	wiEntries := appendMobMetadata(s.table(), nil, nil, wi)
	cel, ok := findMetaEntry(wiEntries, 16)
	if !ok || cel.Serializer != v777.SerBoolean || cel.Value.(bool) {
		t.Fatalf("witch celebrating = %+v, want false", cel)
	}
	dr, ok := findMetaEntry(wiEntries, 17)
	if !ok || dr.Serializer != v777.SerBoolean || !dr.Value.(bool) {
		t.Fatalf("witch drinking = %+v, want true", dr)
	}

	// Offhand usingItem (non-shield) sets both 0x01 and 0x02 in handStates (index 8).
	plH := newStubHandle("minecraft:player")
	pl := &stubLivingEntity{h: plH, usingItem: true, usingOff: true}
	livingEntries := s.appendLivingMetadata(nil, pl, pl)
	hs, ok := findMetaEntry(livingEntries, 8)
	if !ok || hs.Value.(byte) != 0x03 {
		t.Fatalf("offhand handStates = %+v, want 0x03", hs)
	}
}

func TestHurtActionSoundAndEatActionNoCompleteEvent(t *testing.T) {
	s, cap := newCapturingSession(t)

	cowH := newStubHandle("minecraft:cow")
	cow := &stubLivingEntity{h: cowH, pos: mgl64.Vec3{1, 64, 2}}
	s.allocateEntityID(cowH)

	// EatAction must NOT emit EntityEvent 9 (completeUsingItem).
	s.ViewEntityAction(cow, entity.EatAction{})
	// HurtAction must emit HurtAnimation + PlayS2CSoundPacket(entity.cow.hurt).
	s.ViewEntityAction(cow, entity.HurtAction{})

	// Fallback check for unknown mob ID.
	unkH := newStubHandle("minecraft:unknown_live_mob")
	unk := &stubLivingEntity{h: unkH, pos: mgl64.Vec3{0, 64, 0}}
	s.allocateEntityID(unkH)
	s.ViewEntityAction(unk, entity.HurtAction{})

	pkts := waitForPackets(t, cap, 4)
	wantCowHurt, _, _, ok := s.table().ResolveSoundEvent("minecraft:entity.cow.hurt")
	if !ok {
		t.Fatal("missing minecraft:entity.cow.hurt")
	}
	wantGenericHurt, _, _, ok := s.table().ResolveSoundEvent("minecraft:entity.generic.hurt")
	if !ok {
		t.Fatal("missing minecraft:entity.generic.hurt")
	}

	var hurtAnims, sounds int
	var gotCowSound, gotGenericSound bool
	for _, pk := range pkts {
		switch p := pk.(type) {
		case *v777.PlayS2CEntityEventPacket:
			if p.EventID == 9 {
				t.Fatalf("EatAction erroneously emitted EntityEvent 9: %+v", p)
			}
		case *v777.PlayS2CHurtAnimationPacket:
			hurtAnims++
		case *v777.PlayS2CSoundPacket:
			sounds++
			if p.Pitch < 0.8 || p.Pitch > 1.2 {
				t.Fatalf("hurt sound pitch out of range [0.8,1.2]: %v", p.Pitch)
			}
			if p.Source != v777.SoundSourceNeutral && p.Source != v777.SoundSourceHostile && p.Source != v777.SoundSourcePlayers {
				t.Fatalf("invalid hurt sound source: %d", p.Source)
			}
			if p.Sound.ID == wantCowHurt {
				gotCowSound = true
			}
			if p.Sound.ID == wantGenericHurt {
				gotGenericSound = true
			}
		}
	}
	if hurtAnims != 2 || sounds != 2 || !gotCowSound || !gotGenericSound {
		t.Fatalf("got hurtAnims=%d sounds=%d cow=%v generic=%v (pkts=%d)", hurtAnims, sounds, gotCowSound, gotGenericSound, len(pkts))
	}
}

func TestGroundLayerClampingNeverCollapsesToAir(t *testing.T) {
	data := javadata.Latest()
	reg := world.NewBlockRegistry()
	reg.Finalize()
	air := reg.AirRuntimeID()

	for _, name := range []string{"minecraft:leaf_litter", "minecraft:pink_petals", "minecraft:wildflowers"} {
		for growth := range int32(8) {
			for _, facing := range []string{"north", "south", "west", "east"} {
				rid, ok := reg.StateToRuntimeID(name, map[string]any{
					"growth":                       growth,
					"minecraft:cardinal_direction": facing,
				})
				if !ok {
					continue
				}
				got := resolveNativeBlockState(data, reg, world.NativeState{Block: rid, Liquid: air}, false)
				if got == 0 {
					t.Fatalf("%s growth=%d facing=%s collapsed to air (0)", name, growth, facing)
				}
				wantAmount := "4"
				if growth+1 < 4 {
					wantAmount = string(rune('0' + growth + 1))
				}
				propKey := "flower_amount"
				if name == "minecraft:leaf_litter" {
					propKey = "segment_amount"
				}
				wantID, _, _, ok := data.ResolveBlockState(name, map[string]string{propKey: wantAmount, "facing": facing})
				if !ok {
					t.Fatalf("expected Java state missing: %s %s=%s facing=%s", name, propKey, wantAmount, facing)
				}
				if got != wantID {
					t.Fatalf("%s growth=%d facing=%s -> %d, want %d (%s=%s)", name, growth, facing, got, wantID, propKey, wantAmount)
				}
			}
		}
	}
}

func TestJavaOffhandSwapAllowsArbitraryItems(t *testing.T) {
	s := newTestSession(t)
	s.inv = inventory.New(36, nil)
	s.offHand = inventory.New(1, nil)
	sword := item.NewStack(item.Sword{Tier: item.ToolTierDiamond}, 1)
	_ = s.inv.SetItem(0, sword)
	c := &shieldTestControllable{mainHand: sword}
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{Action: v777.ActionSwapItemWithOffhand}, nil, c)
	if !c.offHand.Equal(sword) {
		t.Fatalf("offHand after F swap = %v, want diamond sword", c.offHand)
	}
	if !c.mainHand.Empty() {
		t.Fatalf("mainHand after F swap = %v, want empty", c.mainHand)
	}
}

func TestBlockBreakingSelfEchoSuppressedAndMaterialSoundMapped(t *testing.T) {
	s, cap := newCapturingSession(t)
	s.setBreaking(cube.Pos{10, 64, 10}, cube.FaceUp)

	// Self-echo at s.breakingPos is suppressed.
	s.ViewSound(mgl64.Vec3{10, 64, 10}, sound.BlockBreaking{Block: block.Grass{}})
	// Another block emits material-mapped sound.
	s.ViewSound(mgl64.Vec3{12, 64, 10}, sound.BlockBreaking{Block: block.Grass{}})

	pkts := waitForPackets(t, cap, 1)
	if len(pkts) != 1 {
		t.Fatalf("got %d packets, want 1 (self-echo suppressed)", len(pkts))
	}
	sp, ok := pkts[0].(*v777.PlayS2CSoundPacket)
	if !ok {
		t.Fatalf("packet type = %T, want *v777.PlayS2CSoundPacket", pkts[0])
	}
	wantGrassHit, _, _, _ := s.table().ResolveSoundEvent("minecraft:block.grass.hit")
	if sp.Sound.ID != wantGrassHit {
		t.Fatalf("grass BlockBreaking sound ID = %d, want %d", sp.Sound.ID, wantGrassHit)
	}
}

type creativeDestroyControllable struct {
	stubControllable
	gm        world.GameMode
	destroyed []cube.Pos
}

func (c *creativeDestroyControllable) GameMode() world.GameMode { return c.gm }
func (c *creativeDestroyControllable) CanReach(mgl64.Vec3) bool { return true }
func (c *creativeDestroyControllable) HeldItems() (item.Stack, item.Stack) {
	return item.Stack{}, item.Stack{}
}
func (c *creativeDestroyControllable) DestroyBlock(pos cube.Pos) {
	c.destroyed = append(c.destroyed, pos)
}

func TestCreativeStartDestroyBreaksImmediately(t *testing.T) {
	s := newTestSession(t)
	c := &creativeDestroyControllable{gm: world.GameModeCreative}
	pos := cube.Pos{5, 64, -3}
	_ = s.handlePlayerAction(&v777.PlayC2SPlayerActionPacket{
		Action:    v777.ActionStartDestroyBlock,
		Pos:       java.Position{X: int32(pos[0]), Y: int32(pos[1]), Z: int32(pos[2])},
		Direction: 1,
		Sequence:  7,
	}, nil, c)
	if s.isBreaking() {
		t.Fatal("creative StartDestroyBlock left s.breaking = true")
	}
	if len(c.destroyed) != 1 || c.destroyed[0] != pos {
		t.Fatalf("destroyed = %v, want [%v]", c.destroyed, pos)
	}
}

func TestWriteBatchCoalescesTCPWrites(t *testing.T) {
	srvRaw, cliRaw := net.Pipe()
	cw := &countingWriteConn{Conn: srvRaw}
	sConn := java.NewConn(cw)
	cConn := java.NewConn(cliRaw)
	defer sConn.Close()
	defer cConn.Close()

	s := &Session{conn: sConn}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 3 {
			_, _, _ = cConn.ReadPacket()
		}
	}()
	s.writeBatch([]v777.Packet{
		&v777.PlayS2CSetHeldSlotPacket{Slot: 0},
		&v777.PlayS2CSetHeldSlotPacket{Slot: 1},
		&v777.PlayS2CSetHeldSlotPacket{Slot: 2},
	})
	<-done
	if cw.writes != 1 {
		t.Fatalf("writeBatch performed %d underlying writes for 3 small packets, want 1", cw.writes)
	}
}
