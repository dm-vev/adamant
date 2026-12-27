package codec

import (
	"bytes"
	"net"
	"reflect"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

func testUUID(b byte) [16]byte {
	var u [16]byte
	for i := range u {
		u[i] = b + byte(i)
	}
	return u
}

type customPacketWrapper struct {
	id   int32
	data []byte
}

func (p *customPacketWrapper) ID() int32             { return p.id }
func (p *customPacketWrapper) Encode(w *java.Writer) { w.Bytes(p.data) }
func (p *customPacketWrapper) Decode(r *java.Reader) { p.data = r.Bytes() }

func TestByNumberAndAll(t *testing.T) {
	list := All()
	if len(list) != 5 || list[0].Number != 775 || list[1].Number != 776 || list[2].Number != 777 || list[3].Number != 778 || list[4].Number != 779 {
		t.Fatalf("unexpected codec list: %+v", list)
	}
	for _, want := range []int32{775, 776, 777, 778, 779} {
		c, ok := ByNumber(want)
		if !ok || c.Number != want {
			t.Fatalf("ByNumber(%d) = (%v, %v)", want, c, ok)
		}
	}
	if _, ok := ByNumber(774); ok {
		t.Fatal("ByNumber(774) unexpectedly succeeded")
	}
}

func TestWireIDMapping(t *testing.T) {
	// Login: 0x00..0x05 identity on all three.
	for id := int32(0); id <= v777.LoginS2CCookieReq; id++ {
		for _, c := range All() {
			got, ok := c.WireID(StateLogin, id)
			if !ok || got != id {
				t.Fatalf("v%d login WireID(0x%02X) = (0x%02X, %v)", c.Number, id, got, ok)
			}
		}
	}

	// Config: 777 is 0x00..0x14; 775/776 omit 0x0A post_effects and shift 0x0B..0x14 by -1.
	for id := int32(0); id <= v777.ConfigS2CCodeOfConduct; id++ {
		got777, ok777 := V777.WireID(StateConfig, id)
		if !ok777 || got777 != id {
			t.Fatalf("v777 config WireID(0x%02X) = (0x%02X, %v)", id, got777, ok777)
		}
		for _, c := range []*Codec{V775, V776} {
			got, ok := c.WireID(StateConfig, id)
			switch {
			case id == v777.ConfigS2CPostEffects:
				if ok {
					t.Fatalf("v%d config WireID(0x0A) unexpectedly true (%d)", c.Number, got)
				}
			case id > v777.ConfigS2CPostEffects:
				if !ok || got != id-1 {
					t.Fatalf("v%d config WireID(0x%02X) = (0x%02X, %v), want 0x%02X", c.Number, id, got, ok, id-1)
				}
			default:
				if !ok || got != id {
					t.Fatalf("v%d config WireID(0x%02X) = (0x%02X, %v), want 0x%02X", c.Number, id, got, ok, id)
				}
			}
		}
	}

	// Play: 777 is 0x00..0x8F; verify all three omissions/translations and shifts.
	for id := int32(0); id <= v777.PlayS2CShowDialog; id++ {
		got777, ok777 := V777.WireID(StatePlay, id)
		if !ok777 || got777 != id {
			t.Fatalf("v777 play WireID(0x%02X) = (0x%02X, %v)", id, got777, ok777)
		}
		for _, c := range []*Codec{V775, V776} {
			got, ok := c.WireID(StatePlay, id)
			switch {
			case id == v777.PlayS2CAddTransientBlock || id == v777.PlayS2CPostEffects:
				if ok {
					t.Fatalf("v%d play WireID(0x%02X) should be omitted", c.Number, id)
				}
			case id == v777.PlayS2CSwingAnimation:
				if !ok || got != v777.PlayS2CAnimate {
					t.Fatalf("v%d play WireID(0x7B) = (0x%02X, %v), want 0x02", c.Number, got, ok)
				}
			case id > v777.PlayS2CSwingAnimation:
				if !ok || got != id-3 {
					t.Fatalf("v%d play WireID(0x%02X) = (0x%02X, %v), want 0x%02X", c.Number, id, got, ok, id-3)
				}
			case id > v777.PlayS2CPostEffects:
				if !ok || got != id-2 {
					t.Fatalf("v%d play WireID(0x%02X) = (0x%02X, %v), want 0x%02X", c.Number, id, got, ok, id-2)
				}
			case id > v777.PlayS2CAddTransientBlock:
				if !ok || got != id-1 {
					t.Fatalf("v%d play WireID(0x%02X) = (0x%02X, %v), want 0x%02X", c.Number, id, got, ok, id-1)
				}
			default:
				if !ok || got != id {
					t.Fatalf("v%d play WireID(0x%02X) = (0x%02X, %v), want 0x%02X", c.Number, id, got, ok, id)
				}
			}
		}
	}

	// Out-of-range / invalid states.
	if _, ok := V775.WireID(StateLogin, 0x06); ok {
		t.Fatal("expected out-of-range login ID to return false")
	}
	if _, ok := V777.WireID(State(99), 0); ok {
		t.Fatal("expected unknown state to return false")
	}
}

func TestEncodeCustomPacketWrapperAndOmissions(t *testing.T) {
	chunk := &customPacketWrapper{id: v777.PlayS2CLevelChunkWithLight, data: []byte{1, 2, 3, 4}}
	for _, tc := range []struct {
		c      *Codec
		wantID int32
	}{
		{V775, 0x2D},
		{V776, 0x2D},
		{V777, 0x2E},
	} {
		id, body, send, err := tc.c.EncodePacket(StatePlay, chunk)
		if err != nil || !send || id != tc.wantID || !bytes.Equal(body, chunk.data) {
			t.Fatalf("v%d custom chunk = (0x%02X, %x, %v, %v)", tc.c.Number, id, body, send, err)
		}
	}

	adv := &customPacketWrapper{id: v777.PlayS2CUpdateAdvancements, data: []byte{9, 8}}
	for _, tc := range []*Codec{V775, V776} {
		if _, _, _, err := tc.EncodePacket(StatePlay, adv); err == nil {
			t.Fatalf("v%d should reject untranslated PlayS2CUpdateAdvancements", tc.Number)
		}
	}
	if id, body, send, err := V777.EncodePacket(StatePlay, adv); err != nil || !send || id != v777.PlayS2CUpdateAdvancements || !bytes.Equal(body, adv.data) {
		t.Fatalf("v777 adv wrapper = (0x%02X, %x, %v, %v)", id, body, send, err)
	}

	omitted := []struct {
		state State
		pk    v777.Packet
		id777 int32
	}{
		{StateConfig, &v777.ConfigPostEffectsPacket{Effects: []string{"minecraft:blur"}}, v777.ConfigS2CPostEffects},
		{StatePlay, &customPacketWrapper{id: v777.PlayS2CAddTransientBlock, data: []byte{1}}, v777.PlayS2CAddTransientBlock},
		{StatePlay, &v777.PlayS2CPostEffectsPacket{}, v777.PlayS2CPostEffects},
	}
	for _, o := range omitted {
		for _, c := range []*Codec{V775, V776} {
			if _, _, send, err := c.EncodePacket(o.state, o.pk); err != nil || send {
				t.Fatalf("v%d %T should be omitted, got send=%v err=%v", c.Number, o.pk, send, err)
			}
		}
		id, _, send, err := V777.EncodePacket(o.state, o.pk)
		if err != nil || !send || id != o.id777 {
			t.Fatalf("v777 %T = (0x%02X, %v, %v)", o.pk, id, send, err)
		}
	}

	// Nil packet & invalid packet ID errors.
	if _, _, send, err := V775.EncodePacket(StatePlay, nil); err != nil || send {
		t.Fatalf("nil packet got send=%v err=%v", send, err)
	}
	if _, _, _, err := V775.EncodePacket(StateLogin, &v777.PlayS2CPostEffectsPacket{}); err == nil {
		t.Fatal("expected error encoding out-of-range ID in login state")
	}
}

func TestLoginFinishedDelta(t *testing.T) {
	pk := &v777.LoginFinishedPacket{
		Profile: v777.GameProfile{
			ID:         testUUID(1),
			Name:       "Steve",
			Properties: []v777.ProfileProperty{{Name: "textures", Value: "val"}},
		},
		SessionID: testUUID(0xA0),
	}

	var wantProfile java.Writer
	v777.EncodeGameProfile(&wantProfile, pk.Profile)

	id775, body775, send775, err := V775.EncodePacket(StateLogin, pk)
	if err != nil || !send775 || id775 != v777.LoginS2CFinished {
		t.Fatalf("v775 login finished err=%v send=%v id=%d", err, send775, id775)
	}
	if !bytes.Equal(body775, wantProfile.B) {
		t.Fatalf("v775 login finished = %x, want %x (no SessionID)", body775, wantProfile.B)
	}

	for _, c := range []*Codec{V776, V777} {
		id, body, send, err := c.EncodePacket(StateLogin, pk)
		if err != nil || !send || id != v777.LoginS2CFinished {
			t.Fatalf("v%d login finished err=%v send=%v id=%d", c.Number, err, send, id)
		}
		if len(body) != len(wantProfile.B)+16 || !bytes.Equal(body[:len(wantProfile.B)], wantProfile.B) || !bytes.Equal(body[len(wantProfile.B):], pk.SessionID[:]) {
			t.Fatalf("v%d login finished bytes mismatch", c.Number)
		}
	}
}

func TestPlayS2CLoginAndRespawnDelta(t *testing.T) {
	spawn := v777.CommonPlayerSpawnInfo{
		DimensionTypeID:   0,
		Dimension:         "minecraft:overworld",
		HashedSeed:        12345,
		GameType:          v777.GameTypeCreative,
		PreviousGameType:  java.None[int32](),
		IsDebug:           false,
		IsFlat:            true,
		LastDeathLocation: java.Some(v777.GlobalPos{Dimension: "minecraft:overworld", Pos: java.Position{X: 1, Y: 64, Z: 2}}),
		PortalCooldown:    10,
		SeaLevel:          63,
	}
	login := &v777.PlayS2CLoginPacket{
		PlayerID:              42,
		Hardcore:              false,
		Levels:                []string{"minecraft:overworld"},
		MaxPlayers:            20,
		ChunkRadius:           8,
		SimulationDistance:    8,
		ReducedDebugInfo:      false,
		ShowDeathScreen:       true,
		DoLimitedCrafting:     false,
		CommonPlayerSpawnInfo: spawn,
		OnlineMode:            true,
		EnforcesSecureChat:    false,
	}

	// Build expected 775 / 776 prefix up through legacy spawn info.
	buildLegacyPrefix := func(prev int8) []byte {
		var w java.Writer
		w.Int32(42)
		w.Bool(false)
		java.WriteSlice(&w, login.Levels, (*java.Writer).String)
		w.VarInt(20)
		w.VarInt(8)
		w.VarInt(8)
		w.Bool(false)
		w.Bool(true)
		w.Bool(false)
		w.VarInt(0)
		w.String("minecraft:overworld")
		w.Int64(12345)
		w.Int8(int8(v777.GameTypeCreative))
		w.Int8(prev)
		w.Bool(false)
		w.Bool(true)
		java.WriteOptional(&w, spawn.LastDeathLocation, v777.EncodeGlobalPos)
		w.VarInt(10)
		w.VarInt(63)
		return w.B
	}

	prefix := buildLegacyPrefix(-1)
	want775 := append(append([]byte(nil), prefix...), 0)    // no OnlineMode, EnforcesSecureChat=false
	want776 := append(append([]byte(nil), prefix...), 1, 0) // OnlineMode=true, EnforcesSecureChat=false

	id775, b775, send, err := V775.EncodePacket(StatePlay, login)
	if err != nil || !send || id775 != 0x31 || !bytes.Equal(b775, want775) {
		t.Fatalf("v775 login = (0x%02X, %x), want (0x31, %x), err=%v", id775, b775, want775, err)
	}
	id776, b776, send, err := V776.EncodePacket(StatePlay, login)
	if err != nil || !send || id776 != 0x31 || !bytes.Equal(b776, want776) {
		t.Fatalf("v776 login = (0x%02X, %x), want (0x31, %x), err=%v", id776, b776, want776, err)
	}

	// Respawn with Some(PreviousGameType) on 775/776 vs 777: decode ALL fields.
	spawn.PreviousGameType = java.Some(v777.GameTypeAdventure)
	respawn := &v777.PlayS2CRespawnPacket{CommonPlayerSpawnInfo: spawn, DataToKeep: 3}
	for _, c := range []*Codec{V775, V776} {
		idR, bR, _, err := c.EncodePacket(StatePlay, respawn)
		if err != nil || idR != 0x52 {
			t.Fatalf("v%d respawn id = 0x%02X, err=%v", c.Number, idR, err)
		}
		r := java.NewReader(bR)
		dimID, dimName, seed := r.VarInt(), r.String(), r.Int64()
		gt, pgt := r.Int8(), r.Int8()
		isDbg, isFlat := r.Bool(), r.Bool()
		death := java.ReadOptional(r, v777.DecodeGlobalPos)
		portalCD, sea, dtk := r.VarInt(), r.VarInt(), r.Byte()
		if r.Err() != nil || r.Len() != 0 || dimID != 0 || dimName != "minecraft:overworld" || seed != 12345 ||
			gt != int8(v777.GameTypeCreative) || pgt != int8(v777.GameTypeAdventure) ||
			isDbg || !isFlat || !death.Set || portalCD != 10 || sea != 63 || dtk != 3 {
			t.Fatalf("v%d respawn decode mismatch: err=%v rem=%d (%d %q %d %d %d %v %v)", c.Number, r.Err(), r.Len(), dimID, dimName, gt, pgt, sea, death.Set, dtk)
		}
	}
	idR777, bR777, _, err := V777.EncodePacket(StatePlay, respawn)
	if err != nil || idR777 != v777.PlayS2CRespawn {
		t.Fatalf("v777 respawn id = 0x%02X, err=%v", idR777, err)
	}
	var gotRespawn777 v777.PlayS2CRespawnPacket
	rr777 := java.NewReader(bR777)
	gotRespawn777.Decode(rr777)
	if rr777.Err() != nil || rr777.Len() != 0 || !reflect.DeepEqual(&gotRespawn777, respawn) {
		t.Fatalf("v777 respawn round-trip mismatch: err=%v rem=%d", rr777.Err(), rr777.Len())
	}

	// Ensure v777 round-trips login cleanly via canonical decoder/encoder.
	id777, b777, _, err := V777.EncodePacket(StatePlay, login)
	if err != nil || id777 != v777.PlayS2CLogin {
		t.Fatalf("v777 login id = 0x%02X, err=%v", id777, err)
	}
	var decoded v777.PlayS2CLoginPacket
	decoded.Decode(java.NewReader(b777))
	if !reflect.DeepEqual(&decoded, login) {
		t.Fatalf("v777 login round-trip mismatch: %+v != %+v", &decoded, login)
	}
}

func TestPlayS2CMovementAndSyncDeltas(t *testing.T) {
	// 1. MoveEntityRot: OnGround LAST in 775/776 vs FIRST in 777.
	rot := &v777.PlayS2CMoveEntityRotPacket{EntityID: 5, OnGround: true, YRot: 90, XRot: 180}
	for _, c := range []*Codec{V775, V776} {
		id, b, send, err := c.EncodePacket(StatePlay, rot)
		if err != nil || !send || id != 0x38 || !bytes.Equal(b, []byte{0x05, 0x40, 0x80, 0x01}) {
			t.Fatalf("v%d rot = (0x%02X, %x, %v)", c.Number, id, b, err)
		}
	}
	if id, b, _, err := V777.EncodePacket(StatePlay, rot); err != nil || id != 0x39 || !bytes.Equal(b, []byte{0x05, 0x01, 0x40, 0x80}) {
		t.Fatalf("v777 rot = (0x%02X, %x, %v)", id, b, err)
	}

	// 2. MoveEntityPos (both linear and stepped VecDelta summed + clamped).
	posStepped := &v777.PlayS2CMoveEntityPosPacket{
		EntityID: 7,
		Delta:    v777.VecDelta{Steps: []v777.VecDeltaStep{{Ticks: 1, XA: 100, YA: -200, ZA: 300}, {Ticks: 1, XA: 50, YA: 300, ZA: -100}}},
		OnGround: true,
	}
	id, b, _, err := V775.EncodePacket(StatePlay, posStepped)
	wantPos := []byte{0x07, 0x00, 150, 0x00, 100, 0x00, 200, 0x01}
	if err != nil || id != 0x35 || !bytes.Equal(b, wantPos) {
		t.Fatalf("v775 stepped move pos = (0x%02X, %x), want %x, err=%v", id, b, wantPos, err)
	}

	// 3. MoveEntityPosRot.
	posRot := &v777.PlayS2CMoveEntityPosRotPacket{
		EntityID: 9,
		Delta:    v777.VecDelta{XA: 1, YA: 2, ZA: 3},
		OnGround: true,
		YRot:     90,
		XRot:     180,
	}
	id, b, _, err = V776.EncodePacket(StatePlay, posRot)
	wantPosRot := []byte{0x09, 0x00, 0x01, 0x00, 0x02, 0x00, 0x03, 0x40, 0x80, 0x01}
	if err != nil || id != 0x36 || !bytes.Equal(b, wantPosRot) {
		t.Fatalf("v776 move posrot = (0x%02X, %x), want %x, err=%v", id, b, wantPosRot, err)
	}

	// 4. EntityPositionSync: PositionMoveRotation (Pos, Delta=0, Yaw, Pitch) + OnGround, NO StepCount/Type VarInt.
	sync := &v777.PlayS2CEntityPositionSyncPacket{
		EntityID: 12,
		Position: v777.PositionPath{
			Type:  1,
			Steps: []v777.PositionStep{{Pos: v777.Vec3{X: 1, Y: 2, Z: 3}, TickOffset: 1}, {Pos: v777.Vec3{X: 10, Y: 64, Z: -20}, TickOffset: 2}},
		},
		YRot:     45.5,
		XRot:     -12.25,
		OnGround: true,
	}
	var wantSync java.Writer
	wantSync.VarInt(12)
	v777.EncodePositionMoveRotation(&wantSync, v777.PositionMoveRotation{
		Pos:   v777.Vec3{X: 10, Y: 64, Z: -20},
		Yaw:   45.5,
		Pitch: -12.25,
	})
	wantSync.Bool(true)

	id, b, _, err = V775.EncodePacket(StatePlay, sync)
	if err != nil || id != 0x23 || !bytes.Equal(b, wantSync.B) {
		t.Fatalf("v775 entity pos sync mismatch (id=0x%02X, err=%v)", id, err)
	}
}

func TestPlayS2CAnimateAndSwingDelta(t *testing.T) {
	cases := []struct {
		action777 uint8
		want775   uint8
	}{
		{0, 2}, // WAKE_UP
		{1, 4}, // CRIT
		{2, 5}, // MAGIC_CRIT
	}
	for _, tc := range cases {
		pk := &v777.PlayS2CAnimatePacket{EntityID: 44, Action: tc.action777}
		for _, c := range []*Codec{V775, V776} {
			id, b, _, err := c.EncodePacket(StatePlay, pk)
			if err != nil || id != 0x02 || !bytes.Equal(b, []byte{44, tc.want775}) {
				t.Fatalf("v%d animate %d = (0x%02X, %x, %v)", c.Number, tc.action777, id, b, err)
			}
		}
		if id, b, _, err := V777.EncodePacket(StatePlay, pk); err != nil || id != 0x02 || !bytes.Equal(b, []byte{44, tc.action777}) {
			t.Fatalf("v777 animate %d mismatch", tc.action777)
		}
	}
	if _, _, _, err := V775.EncodePacket(StatePlay, &v777.PlayS2CAnimatePacket{EntityID: 1, Action: 3}); err == nil {
		t.Fatal("expected error for unknown v777 animate action 3 on v775")
	}

	// SwingAnimation -> animate action 0 (main) / 3 (off) on 775/776; 0x7B (4 VarInts) on 777.
	for _, tc := range []struct {
		hand   int32
		wantOp uint8
	}{
		{v777.HandMain, 0},
		{v777.HandOff, 3},
	} {
		swing := &v777.PlayS2CSwingAnimationPacket{EntityID: 77, Hand: tc.hand, SwingTypeID: 1, Duration: 6}
		for _, c := range []*Codec{V775, V776} {
			id, b, send, err := c.EncodePacket(StatePlay, swing)
			if err != nil || !send || id != 0x02 || !bytes.Equal(b, []byte{77, tc.wantOp}) {
				t.Fatalf("v%d swing hand=%d = (0x%02X, %x, %v)", c.Number, tc.hand, id, b, err)
			}
		}
		id, b, send, err := V777.EncodePacket(StatePlay, swing)
		if err != nil || !send || id != 0x7B || !bytes.Equal(b, []byte{77, byte(tc.hand), 1, 6}) {
			t.Fatalf("v777 swing = (0x%02X, %x, %v)", id, b, err)
		}
	}
}

func TestPlayS2CExplodeAndParticlesDelta(t *testing.T) {
	// Test item particle carrying PotionContents (775 type=47, 776 type=54, 777 type=57; component 51 in 775/776 vs 53 in 777).
	potionPatch := v777.DataComponentPatch{
		Added: []v777.DataComponent{{
			TypeID: 51,
			Value:  v777.PotionContents{Potion: java.Some[int32](5)},
		}},
	}
	part775 := v777.ParticleOptions{
		TypeID: 47, // item in 775
		Item:   v777.ItemStack{ItemID: 100, Count: 1, Patch: potionPatch},
	}
	part776 := v777.ParticleOptions{
		TypeID: 54, // item in 776
		Item:   v777.ItemStack{ItemID: 100, Count: 1, Patch: potionPatch},
	}
	part777 := v777.ParticleOptions{
		TypeID: 57, // item in 777
		Item: v777.ItemStack{
			ItemID: 100,
			Count:  1,
			Patch: v777.DataComponentPatch{
				Added: []v777.DataComponent{{
					TypeID: v777.ComponentPotionContents,
					Value:  v777.PotionContents{Potion: java.Some[int32](5)},
				}},
			},
		},
	}

	// LevelParticles: 775/776 write MaxSpeed = max(X,Y,Z), Int32(Count), Particle LAST.
	for _, tc := range []struct {
		c    *Codec
		part v777.ParticleOptions
	}{
		{V775, part775},
		{V776, part776},
	} {
		lp := &v777.PlayS2CLevelParticlesPacket{
			Particle:          tc.part,
			OverrideLimiter:   true,
			AlwaysShow:        true,
			X:                 1,
			Y:                 2,
			Z:                 3,
			XDist:             0.1,
			YDist:             0.2,
			ZDist:             0.3,
			XMaxSpeed:         0.25,
			YMaxSpeed:         1.75,
			ZMaxSpeed:         0.5,
			Count:             200, // >127 so big-endian Int32 vs VarInt differs!
			RandomizationType: 1,
		}
		id, b, send, err := tc.c.EncodePacket(StatePlay, lp)
		if err != nil || !send || id != 0x2F {
			t.Fatalf("v%d level particles id=0x%02X send=%v err=%v", tc.c.Number, id, send, err)
		}
		r := java.NewReader(b)
		override, always := r.Bool(), r.Bool()
		if !override || !always {
			t.Fatal("expected OverrideLimiter and AlwaysShow true")
		}
		_, _, _ = r.Float64(), r.Float64(), r.Float64()
		_, _, _ = r.Float32(), r.Float32(), r.Float32()
		if spd, cnt := r.Float32(), r.Int32(); spd != 1.75 || cnt != 200 {
			t.Fatalf("v%d speed=%v count=%d, want (1.75, 200)", tc.c.Number, spd, cnt)
		}
		decPart := v777.DecodeParticleOptionsWith(r, particleMapper(tc.c.Number), mapComponent775776)
		if r.Err() != nil || r.Len() != 0 || decPart.TypeID != tc.part.TypeID || decPart.Item.ItemID != 100 {
			t.Fatalf("v%d trailing particle decode failed: part=%+v err=%v rem=%d", tc.c.Number, decPart, r.Err(), r.Len())
		}
	}

	// Verify v777 puts Particle FIRST and Count as VarInt + RandomizationType.
	lp777 := &v777.PlayS2CLevelParticlesPacket{Particle: part777, Count: 200, RandomizationType: 2}
	id777, b777, _, err := V777.EncodePacket(StatePlay, lp777)
	if err != nil || id777 != v777.PlayS2CLevelParticles {
		t.Fatalf("v777 level particles id=0x%02X err=%v", id777, err)
	}
	var round v777.PlayS2CLevelParticlesPacket
	round.Decode(java.NewReader(b777))
	if round.Count != 200 || round.RandomizationType != 2 || round.Particle.TypeID != 57 {
		t.Fatalf("v777 level particles round-trip mismatch: %+v", round)
	}

	// Explode: omits PlaySound on 775/776; shifts particle IDs (e.g. dust: 14 in 775, 21 in 776/777).
	exp775 := &v777.PlayS2CExplodePacket{
		Center:            v777.Vec3{X: 1, Y: 64, Z: 1},
		Radius:            4,
		BlockCount:        10,
		ExplosionParticle: v777.ParticleOptions{TypeID: 14, Color: 0x112233, Scale: 1.5},
		ExplosionSound:    v777.SoundEventHolder{ID: 12},
		BlockParticles: []v777.WeightedExplosionParticle{{
			Particle: v777.ParticleOptions{TypeID: 105, Delay: 5}, // shriek in 775
			Scaling:  1,
			Speed:    0.5,
			Weight:   1,
		}},
		PlaySound: true,
	}
	idExp, bExp, _, err := V775.EncodePacket(StatePlay, exp775)
	if err != nil || idExp != 0x24 {
		t.Fatalf("v775 explode id=0x%02X err=%v", idExp, err)
	}
	// Compare against expected v777 payload (omitting PlaySound and mapping particle IDs).
	exp777 := *exp775
	exp777.ExplosionParticle.TypeID = 21
	exp777.BlockParticles = []v777.WeightedExplosionParticle{{Particle: v777.ParticleOptions{TypeID: 115, Delay: 5}, Scaling: 1, Speed: 0.5, Weight: 1}}
	_, bExp777, _, err := V777.EncodePacket(StatePlay, &exp777)
	if err != nil || len(bExp777) != len(bExp)+1 {
		t.Fatalf("v775 explode len = %d vs v777 = %d (err=%v)", len(bExp), len(bExp777), err)
	}
	re := java.NewReader(bExp)
	_ = v777.DecodeVec3(re)
	if _, _ = re.Float32(), re.Int32(); re.Bool() {
		_ = v777.DecodeVec3(re)
	}
	ep := v777.DecodeParticleOptionsWith(re, particleMapper(775), mapComponent775776)
	_ = v777.DecodeSoundEventHolder(re)
	bpCount := re.VarInt()
	bp := v777.DecodeParticleOptionsWith(re, particleMapper(775), mapComponent775776)
	_, _, _ = re.Float32(), re.Float32(), re.VarInt()
	if re.Err() != nil || re.Len() != 0 || ep.TypeID != 14 || ep.Color != 0x112233 || bpCount != 1 || bp.TypeID != 105 || bp.Delay != 5 {
		t.Fatalf("v775 explode decode mismatch: ep=%+v bp=%+v err=%v rem=%d", ep, bp, re.Err(), re.Len())
	}
}

func TestPlayS2COpenSignAndTeamDelta(t *testing.T) {
	sign := &v777.PlayS2COpenSignEditorPacket{Pos: java.Position{X: 1, Y: 64, Z: -2}, IsFrontText: true}
	for _, front := range []bool{true, false} {
		sign.IsFrontText = front
		wantByte := byte(0)
		wantSlot := byte(v777.SignSlotBack)
		if front {
			wantByte = 1
			wantSlot = byte(v777.SignSlotFront)
		}
		for _, c := range []*Codec{V775, V776} {
			id, b, _, err := c.EncodePacket(StatePlay, sign)
			if err != nil || id != 0x3C || len(b) != 9 || b[8] != wantByte {
				t.Fatalf("v%d open sign(%v) = (0x%02X, %x, err=%v)", c.Number, front, id, b, err)
			}
		}
		if id, b, _, err := V777.EncodePacket(StatePlay, sign); err != nil || id != 0x3D || len(b) != 9 || b[8] != wantSlot {
			t.Fatalf("v777 open sign(%v) mismatch: (0x%02X, %x, %v)", front, id, b, err)
		}
	}

	team := &v777.PlayS2CSetPlayerTeamPacket{
		Name:   "blue",
		Method: 0,
		Parameters: java.Some(v777.TeamParameters{
			DisplayName:       "Blue",
			PlayerPrefix:      "[B] ",
			PlayerSuffix:      "!",
			NameTagVisibility: 1,
			CollisionRule:     2,
			Color:             -1, // maps to RESET (21) in 775, Bool(false) in 776/777
			Options:           3,
		}),
		Players: []string{"Alex"},
	}

	// 775 field order: displayName, options, nameTagVis, collisionRule, VarInt color(21), prefix, suffix.
	id, b775, _, err := V775.EncodePacket(StatePlay, team)
	if err != nil || id != 0x6D {
		t.Fatalf("v775 team id=0x%02X err=%v", id, err)
	}
	r := java.NewReader(b775)
	if r.String() != "blue" || r.Int8() != 0 {
		t.Fatal("v775 team header mismatch")
	}
	if dn, opt, vis, col, clr, pfx, sfx := r.NetworkNBT(), r.Byte(), r.VarInt(), r.VarInt(), r.VarInt(), r.NetworkNBT(), r.NetworkNBT(); dn != "Blue" || opt != 3 || vis != 1 || col != 2 || clr != 21 || pfx != "[B] " || sfx != "!" {
		t.Fatalf("v775 team params = (%v, %d, %d, %d, %d, %v, %v)", dn, opt, vis, col, clr, pfx, sfx)
	}
	players := java.ReadSlice(r, 16, (*java.Reader).String)
	if r.Err() != nil || r.Len() != 0 || !slices.Equal(players, []string{"Alex"}) {
		t.Fatalf("v775 team trailing players = %v err=%v rem=%d", players, r.Err(), r.Len())
	}
	// Formatting code 16..20 should clamp to 21 in v775 just like v777 resets invalid color.
	team.Parameters.Val.Color = 18
	_, b775Clamp, _, _ := V775.EncodePacket(StatePlay, team)
	rClamp := java.NewReader(b775Clamp)
	_, _, _, _, _, _, clrClamp := rClamp.String(), rClamp.Int8(), rClamp.NetworkNBT(), rClamp.Byte(), rClamp.VarInt(), rClamp.VarInt(), rClamp.VarInt()
	if clrClamp != 21 {
		t.Fatalf("v775 team color 18 clamped to %d, want 21", clrClamp)
	}
	team.Parameters.Val.Color = -1

	// 776 matches 777 layout on shifted wire ID 0x6D.
	id776, b776, _, err := V776.EncodePacket(StatePlay, team)
	_, b777, _, err777 := V777.EncodePacket(StatePlay, team)
	if err != nil || err777 != nil || id776 != 0x6D || !bytes.Equal(b776, b777) {
		t.Fatalf("v776 team should match v777 payload (id=0x%02X, err=%v/%v)", id776, err, err777)
	}
}

func TestDataComponentsAndEntityDataDelta(t *testing.T) {
	// Exercise shifted components (42 StoredEnchantments, 44 DyedColor, 46 MapID, 51 PotionContents).
	item775 := v777.ItemStack{
		ItemID: 42,
		Count:  2,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{
				{TypeID: 42, Value: []v777.EnchantmentEntry{{ID: 9, Level: 4}}},
				{TypeID: 44, Value: int32(0x112233)},
				{TypeID: 46, Value: int32(77)},
				{TypeID: 51, Value: v777.PotionContents{Potion: java.Some[int32](3)}},
			},
		},
	}
	item777 := v777.ItemStack{
		ItemID: 42,
		Count:  2,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{
				{TypeID: v777.ComponentStoredEnchantments, Value: []v777.EnchantmentEntry{{ID: 9, Level: 4}}},
				{TypeID: v777.ComponentDyedColor, Value: int32(0x112233)},
				{TypeID: v777.ComponentMapID, Value: int32(77)},
				{TypeID: v777.ComponentPotionContents, Value: v777.PotionContents{Potion: java.Some[int32](3)}},
			},
		},
	}

	assertItem775 := func(t *testing.T, r *java.Reader, want v777.ItemStack) {
		t.Helper()
		got := v777.DecodeItemStackWith(r, false, mapComponent775776)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("item mismatch:\n got: %+v\nwant: %+v", got, want)
		}
	}

	// Verify V775/V776 full payload round-trip for all 7 item/entity carriers, and V777 canonical decode.
	for _, c := range []*Codec{V775, V776, V777} {
		it := item775
		if c.Number == 777 {
			it = item777
		}
		partID := int32(14)
		if c.Number != 775 {
			partID = 21
		}
		decodeItem := func(r *java.Reader) v777.ItemStack {
			if c.Number == 777 {
				return v777.DecodeItemStackWith(r, false, nil)
			}
			return v777.DecodeItemStackWith(r, false, mapComponent775776)
		}

		// 1. ContainerSetContent
		_, b, _, err := c.EncodePacket(StatePlay, &v777.PlayS2CContainerSetContentPacket{ContainerID: 1, StateID: 2, Items: []v777.ItemStack{it}, CarriedItem: it})
		if err != nil {
			t.Fatalf("v%d content: %v", c.Number, err)
		}
		r := java.NewReader(b)
		if cid, sid := r.VarInt(), r.VarInt(); cid != 1 || sid != 2 {
			t.Fatalf("v%d content header (%d,%d)", c.Number, cid, sid)
		}
		if list := java.ReadSlice(r, 256, decodeItem); len(list) != 1 || !reflect.DeepEqual(list[0], it) {
			t.Fatalf("v%d content items mismatch: %+v", c.Number, list)
		}
		if carried := decodeItem(r); !reflect.DeepEqual(carried, it) || r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d content carried/end err=%v rem=%d", c.Number, r.Err(), r.Len())
		}

		// 2. ContainerSetSlot
		_, b, _, err = c.EncodePacket(StatePlay, &v777.PlayS2CContainerSetSlotPacket{ContainerID: 1, StateID: 2, Slot: 5, Item: it})
		r = java.NewReader(b)
		if cid, sid, sl, got := r.VarInt(), r.VarInt(), r.Int16(), decodeItem(r); err != nil || cid != 1 || sid != 2 || sl != 5 || !reflect.DeepEqual(got, it) || r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d slot err=%v/%v rem=%d", c.Number, err, r.Err(), r.Len())
		}

		// 3. SetCursorItem
		_, b, _, err = c.EncodePacket(StatePlay, &v777.PlayS2CSetCursorItemPacket{Contents: it})
		r = java.NewReader(b)
		if got := decodeItem(r); err != nil || !reflect.DeepEqual(got, it) || r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d cursor err=%v/%v rem=%d", c.Number, err, r.Err(), r.Len())
		}

		// 4. SetEquipment (multi-slot MSB continuation bit)
		_, b, _, err = c.EncodePacket(StatePlay, &v777.PlayS2CSetEquipmentPacket{EntityID: 7, Slots: []v777.EquipmentEntry{{Slot: 0, Item: it}, {Slot: 5, Item: it}}})
		r = java.NewReader(b)
		eid := r.VarInt()
		s0, i0 := r.Byte(), decodeItem(r)
		s1, i1 := r.Byte(), decodeItem(r)
		if err != nil || eid != 7 || s0 != 0x80 || s1 != 0x05 || !reflect.DeepEqual(i0, it) || !reflect.DeepEqual(i1, it) || r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d equip err=%v/%v rem=%d s=(%x,%x)", c.Number, err, r.Err(), r.Len(), s0, s1)
		}

		// 5. SetPlayerInventory
		_, b, _, err = c.EncodePacket(StatePlay, &v777.PlayS2CSetPlayerInventoryPacket{Slot: 3, Contents: it})
		r = java.NewReader(b)
		if sl, got := r.VarInt(), decodeItem(r); err != nil || sl != 3 || !reflect.DeepEqual(got, it) || r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d player inv err=%v/%v rem=%d", c.Number, err, r.Err(), r.Len())
		}

		// 6. MerchantOffers
		_, b, _, err = c.EncodePacket(StatePlay, &v777.PlayS2CMerchantOffersPacket{
			ContainerID: 4,
			Offers:      []v777.MerchantOffer{{CostA: v777.ItemCost{ItemID: 1, Count: 1}, Result: it}},
		})
		r = java.NewReader(b)
		if cid := r.VarInt(); err != nil || cid != 4 {
			t.Fatalf("v%d merchant cid=%d err=%v", c.Number, cid, err)
		}
		if c.Number != 777 {
			cnt := r.VarInt()
			costID, costCount, compLen := r.VarInt(), r.VarInt(), r.VarInt()
			res := decodeItem(r)
			_ = r.Bool()
			_, _, _, _, _, _, _ = r.Bool(), r.Int32(), r.Int32(), r.Int32(), r.Int32(), r.Float32(), r.Int32()
			_, _, _, _ = r.VarInt(), r.VarInt(), r.Bool(), r.Bool()
			if cnt != 1 || costID != 1 || costCount != 1 || compLen != 0 || !reflect.DeepEqual(res, it) || r.Err() != nil || r.Len() != 0 {
				t.Fatalf("v%d merchant err=%v rem=%d", c.Number, r.Err(), r.Len())
			}
		}

		// 7. SetEntityData (SerItemStack + SerParticle)
		_, b, _, err = c.EncodePacket(StatePlay, &v777.PlayS2CSetEntityDataPacket{
			EntityID: 9,
			Items: []v777.EntityDataEntry{
				{Index: 0, Serializer: v777.SerItemStack, Value: it},
				{Index: 1, Serializer: v777.SerParticle, Value: v777.ParticleOptions{TypeID: partID, Color: 0x010203, Scale: 1.0}},
			},
		})
		if err != nil {
			t.Fatalf("v%d entity data encode: %v", c.Number, err)
		}
		if c.Number != 777 {
			re := java.NewReader(b)
			if eid := re.VarInt(); eid != 9 {
				t.Fatalf("v%d entity id=%d", c.Number, eid)
			}
			_, _ = re.Byte(), re.VarInt()
			assertItem775(t, re, it)
			_, _ = re.Byte(), re.VarInt()
			p := v777.DecodeParticleOptionsWith(re, particleMapper(c.Number), mapComponent775776)
			end := re.Byte()
			if re.Err() != nil || re.Len() != 0 || p.TypeID != partID || p.Color != 0x010203 || end != 0xFF {
				t.Fatalf("v%d entity data decode err=%v rem=%d p=%+v end=%x", c.Number, re.Err(), re.Len(), p, end)
			}
		}
	}

	// Reject SerDyeColor on 775/776, accept on 777.
	dyeData := &v777.PlayS2CSetEntityDataPacket{
		EntityID: 9,
		Items:    []v777.EntityDataEntry{{Index: 2, Serializer: v777.SerDyeColor, Value: int32(14)}},
	}
	for _, c := range []*Codec{V775, V776} {
		if _, _, _, err := c.EncodePacket(StatePlay, dyeData); err == nil {
			t.Fatalf("expected SerDyeColor error on v%d", c.Number)
		}
	}
	if id, _, send, err := V777.EncodePacket(StatePlay, dyeData); err != nil || !send || id != v777.PlayS2CSetEntityData {
		t.Fatalf("v777 SerDyeColor = (0x%02X, %v, %v)", id, send, err)
	}
}

func TestC2SDecodeAllStatesAndDeltas(t *testing.T) {
	// 1. Login C2S (0..4) across all codecs.
	loginC2S := []v777.Packet{
		&v777.LoginHelloC2SPacket{Name: "Steve", ProfileID: testUUID(1)},
		&v777.LoginKeyPacket{KeyBytes: []byte{1, 2}, EncryptedChallenge: []byte{3, 4}},
		&v777.LoginCustomQueryAnswerPacket{TransactionID: 7, Payload: java.Some([]byte{5, 6})},
		&v777.LoginAcknowledgedPacket{},
		&v777.LoginCookieResponsePacket{Key: "adamant:ck", Payload: java.Some([]byte{9})},
	}
	for _, pk := range loginC2S {
		var w java.Writer
		pk.Encode(&w)
		for _, c := range All() {
			if _, isLegacyKey := pk.(*v777.LoginKeyPacket); isLegacyKey && c.Number >= 778 {
				continue
			}
			got, err := c.DecodePacket(StateLogin, pk.ID(), w.B)
			if err != nil || !reflect.DeepEqual(got, pk) {
				t.Fatalf("v%d login decode %T = (%+v, %v)", c.Number, pk, got, err)
			}
		}
	}

	// 2. Config C2S (0..9) across all codecs.
	configC2S := []v777.Packet{
		&v777.ConfigClientInformationPacket{Language: "en_us", ViewDistance: 12, ChatColors: true, ModelCustomisation: 0x7F, MainHand: 1},
		&v777.ConfigCookieResponsePacket{Key: "adamant:c", Payload: java.None[[]byte]()},
		&v777.ConfigCustomPayloadC2SPacket{Channel: "minecraft:brand", Data: []byte("vanilla")},
		&v777.ConfigFinishAckPacket{},
		&v777.ConfigKeepAliveC2SPacket{KeepAliveID: 42},
		&v777.ConfigPongPacket{PongID: 99},
		&v777.ConfigResourcePackPacket{PackID: testUUID(3), Action: 3},
		&v777.ConfigSelectKnownPacksC2SPacket{Packs: []v777.KnownPack{{Namespace: "minecraft", ID: "core", Version: "1.0"}}},
		&v777.ConfigCustomClickActionPacket{ActionID: "adamant:btn", Payload: java.None[any]()},
		&v777.ConfigAcceptCodeOfConductPacket{},
	}
	for _, pk := range configC2S {
		var w java.Writer
		pk.Encode(&w)
		for _, c := range All() {
			got, err := c.DecodePacket(StateConfig, pk.ID(), w.B)
			if err != nil || !reflect.DeepEqual(got, pk) {
				t.Fatalf("v%d config decode %T = (%+v, %v)", c.Number, pk, got, err)
			}
		}
	}

	// 3. Play C2S deltas on 775/776 vs 777.
	// AcceptTeleportation (0x00): VarInt only on 775/776 vs PosRot on 777.
	var w java.Writer
	w.VarInt(77)
	for _, c := range []*Codec{V775, V776} {
		got, err := c.DecodePacket(StatePlay, 0x00, w.B)
		if err != nil || !reflect.DeepEqual(got, &v777.PlayC2SAcceptTeleportationPacket{IDField: 77}) {
			t.Fatalf("v%d accept teleport = (%+v, %v)", c.Number, got, err)
		}
	}
	if _, err := V777.DecodePacket(StatePlay, 0x00, w.B); err == nil {
		t.Fatal("v777 should reject VarInt-only AcceptTeleportation")
	}

	// PlayerAction (0x29): 0->0, 1..7 -> 2..8; action 8 invalid on 775/776.
	for wireAct, wantAct := range map[int32]int32{0: 0, 1: 2, 7: 8} {
		pk := &v777.PlayC2SPlayerActionPacket{Action: wireAct, Pos: java.Position{X: 1, Y: 64, Z: 2}, Direction: 1, Sequence: 3}
		var pw java.Writer
		pk.Encode(&pw)
		for _, c := range []*Codec{V775, V776} {
			got, err := c.DecodePacket(StatePlay, 0x29, pw.B)
			if err != nil {
				t.Fatalf("v%d action %d err=%v", c.Number, wireAct, err)
			}
			if got.(*v777.PlayC2SPlayerActionPacket).Action != wantAct {
				t.Fatalf("v%d action %d -> %d, want %d", c.Number, wireAct, got.(*v777.PlayC2SPlayerActionPacket).Action, wantAct)
			}
		}
	}
	badAct := &v777.PlayC2SPlayerActionPacket{Action: 8}
	var badW java.Writer
	badAct.Encode(&badW)
	if _, err := V775.DecodePacket(StatePlay, 0x29, badW.B); err == nil {
		t.Fatal("expected v775 error for action 8")
	}

	// SignUpdate: wire 0x3D on 775/776 with bool IsFrontText vs wire 0x3E on 777 with VarInt Slot.
	var sw java.Writer
	sw.Position(java.Position{X: 3, Y: 65, Z: -4})
	sw.Bool(true)
	for _, line := range []string{"l1", "l2", "l3", "l4"} {
		sw.String(line)
	}
	for _, c := range []*Codec{V775, V776} {
		got, err := c.DecodePacket(StatePlay, 0x3D, sw.B)
		want := &v777.PlayC2SSignUpdatePacket{Pos: java.Position{X: 3, Y: 65, Z: -4}, Lines: [4]string{"l1", "l2", "l3", "l4"}, Slot: v777.SignSlotFront}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("v%d sign update = (%+v, %v)", c.Number, got, err)
		}
	}

	// CreativeModeSlot: wire 0x38 on 775/776, component 51 decoded as PotionContents.
	var cw java.Writer
	cw.Int16(36)
	v777.EncodeItemStackWith(&cw, v777.ItemStack{
		ItemID: 100,
		Count:  1,
		Patch:  v777.DataComponentPatch{Added: []v777.DataComponent{{TypeID: 51, Value: v777.PotionContents{Potion: java.Some[int32](7)}}}},
	}, true, mapComponent775776)
	gotCreat, err := V775.DecodePacket(StatePlay, 0x38, cw.B)
	if err != nil {
		t.Fatalf("v775 creative mode slot err=%v", err)
	}
	cs := gotCreat.(*v777.PlayC2SSetCreativeModeSlotPacket)
	if cs.SlotNum != 36 || cs.Item.Patch.Added[0].TypeID != 51 || cs.Item.Patch.Added[0].Value.(v777.PotionContents).Potion.Val != 7 {
		t.Fatalf("v775 creative mode slot mismatch: %+v", cs)
	}

	// Spectate (0x3E) & Swing (0x3F -> Punch on main hand, nil on offhand) vs 777 Punch (0x2E) & SpectatorAction (0x3F).
	var v0, v1 java.Writer
	v0.VarInt(v777.HandMain)
	v1.VarInt(v777.HandOff)
	for _, c := range []*Codec{V775, V776} {
		got, err := c.DecodePacket(StatePlay, 0x3F, v0.B)
		if err != nil || !reflect.DeepEqual(got, &v777.PlayC2SPunchPacket{}) {
			t.Fatalf("v%d main swing = (%+v, %v)", c.Number, got, err)
		}
		if got, err := c.DecodePacket(StatePlay, 0x3F, v1.B); err != nil || got != nil {
			t.Fatalf("v%d off swing = (%+v, %v), want nil", c.Number, got, err)
		}
	}
	if got, err := V775.DecodePacket(StatePlay, 0x3E, v0.B); err != nil || got != nil {
		t.Fatalf("v775 spectate_entity = (%+v, %v), want nil", got, err)
	}
	var optW java.Writer
	v777.WriteOptionalVarInt(&optW, java.Some[int32](1))
	if got, err := V776.DecodePacket(StatePlay, 0x3E, optW.B); err != nil || got != nil {
		t.Fatalf("v776 spectator_action = (%+v, %v), want nil", got, err)
	}
	if got, err := V777.DecodePacket(StatePlay, 0x3F, optW.B); err != nil || got != nil {
		t.Fatalf("v777 spectator_action = (%+v, %v), want nil", got, err)
	}
	if got, err := V777.DecodePacket(StatePlay, v777.PlayC2SPunch, nil); err != nil || !reflect.DeepEqual(got, &v777.PlayC2SPunchPacket{}) {
		t.Fatalf("v777 punch = (%+v, %v)", got, err)
	}

	// Shifted modeled packet (e.g. SetCarriedItem: 0x35 on 775/776 vs 0x36 on 777) and unmodeled IDs.
	var slotW java.Writer
	slotW.Int16(4)
	for _, tc := range []struct {
		c  *Codec
		id int32
	}{{V775, 0x35}, {V776, 0x35}, {V777, 0x36}} {
		got, err := tc.c.DecodePacket(StatePlay, tc.id, slotW.B)
		if err != nil || got.(*v777.PlayC2SSetCarriedItemPacket).Slot != 4 {
			t.Fatalf("v%d carried item = (%+v, %v)", tc.c.Number, got, err)
		}
	}
	if got, err := V775.DecodePacket(StatePlay, 0x39, []byte{1, 2, 3}); err != nil || got != nil {
		t.Fatalf("v775 unmodeled SetGameRule = (%+v, %v), want (nil, nil)", got, err)
	}

	// Error cases: unknown IDs, trailing unread bytes, unknown state.
	for _, errCase := range []struct {
		c     *Codec
		state State
		id    int32
		body  []byte
	}{
		{V775, StateLogin, 0x05, nil},
		{V776, StateConfig, 0x0A, nil},
		{V777, StatePlay, 0x45, nil},
		{V775, StatePlay, 0x2C, []byte{0xFF}}, // PlayerLoaded expects empty body
		{V777, State(99), 0x00, nil},
	} {
		if _, err := errCase.c.DecodePacket(errCase.state, errCase.id, errCase.body); err == nil {
			t.Fatalf("expected error for %+v", errCase)
		}
	}
}

func TestWritePacketOverConn(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	client := java.NewConn(a)
	server := java.NewConn(b)

	errCh := make(chan error, 1)
	go func() {
		if err := V775.WritePacket(server, StatePlay, &v777.PlayS2CPostEffectsPacket{}); err != nil {
			errCh <- err
			return
		}
		errCh <- V775.WritePacket(server, StatePlay, &v777.PlayS2CSwingAnimationPacket{EntityID: 19, Hand: v777.HandOff})
	}()

	id, body, err := client.ReadPacket()
	if err != nil {
		t.Fatalf("ReadPacket: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("WritePacket: %v", err)
	}
	if id != v777.PlayS2CAnimate || !bytes.Equal(body, []byte{19, 3}) {
		t.Fatalf("wire packet = (0x%02X, %x), want (0x02, [19 03])", id, body)
	}
}

func TestPlayC2SAllModeledDecode(t *testing.T) {
	sig := bytes.Repeat([]byte{0x5A}, 256)
	lastSeen := v777.LastSeenUpdate{Offset: 2, Acknowledged: []byte{0x0F, 0x00, 0x01}, Checksum: -3}
	sameWire := []v777.Packet{
		&v777.PlayC2SAttackPacket{EntityID: 500},
		&v777.PlayC2SBlockEntityTagQueryPacket{TransactionID: 1, Pos: java.Position{X: 1, Y: 64, Z: 2}},
		&v777.PlayC2SChangeDifficultyPacket{Difficulty: 1},
		&v777.PlayC2SChangeGameModePacket{Mode: v777.GameTypeCreative},
		&v777.PlayC2SChatAckPacket{Offset: 4},
		&v777.PlayC2SChatCommandPacket{Command: "say hello"},
		&v777.PlayC2SChatCommandSignedPacket{Command: "msg Alex hi", Timestamp: 1700000000000, Salt: 123, ArgumentSignatures: []v777.ArgumentSignature{{Name: "message", Signature: sig}}, LastSeen: lastSeen},
		&v777.PlayC2SChatPacket{Message: "hello world", Timestamp: 1700000000000, Salt: 456, Signature: java.Some(sig), LastSeen: lastSeen},
		&v777.PlayC2SChatSessionUpdatePacket{ChatSession: v777.RemoteChatSessionData{SessionID: testUUID(12), ExpiresAt: 1700000000000, PublicKey: []byte{1, 2, 3}, KeySignature: []byte{4, 5}}},
		&v777.PlayC2SChunkBatchReceivedPacket{DesiredChunksPerTick: 8.5},
		&v777.PlayC2SClientCommandPacket{Action: v777.ClientCmdPerformRespawn},
		&v777.PlayC2SClientTickEndPacket{},
		&v777.PlayC2SClientInformationPacket{ConfigClientInformationPacket: v777.ConfigClientInformationPacket{Language: "en_us", ViewDistance: 16, ChatVisibility: 0, ChatColors: true, ModelCustomisation: 0x7F, MainHand: v777.ArmRight, TextFilteringEnabled: false, AllowsListing: true, ParticleStatus: 0}},
		&v777.PlayC2SCommandSuggestionPacket{TransactionID: 11, Command: "/tp @"},
		&v777.PlayC2SConfigurationAcknowledgedPacket{},
		&v777.PlayC2SContainerButtonClickPacket{ContainerID: 3, ButtonID: 1},
		&v777.PlayC2SContainerClickPacket{
			ContainerID: 0, StateID: 12, SlotNum: 36, ButtonNum: 0, ContainerIn: v777.ContainerInputPickup,
			ChangedSlots: []v777.ChangedSlotHash{{Slot: 36, Item: v777.HashedStack{Present: true, ItemID: 1, Count: 64, Added: []v777.HashedComponent{{TypeID: v777.ComponentDamage, CRC32C: -123456}}, Removed: []int32{4}}}},
			CarriedItem:  v777.HashedStack{Present: false},
		},
		&v777.PlayC2SContainerClosePacket{ContainerID: 3},
		&v777.PlayC2SContainerSlotStateChangedPacket{SlotID: 2, ContainerID: 5, NewState: true},
		&v777.PlayC2SCookieResponsePacket{Key: "adamant:ck", Payload: java.Some([]byte{1, 2, 3})},
		&v777.PlayC2SCustomPayloadPacket{Channel: "minecraft:brand", Data: []byte("vanilla")},
		&v777.PlayC2SEditBookPacket{Slot: 0, Pages: []string{"p1", "p2"}, Title: java.Some("Notes")},
		&v777.PlayC2SEntityTagQueryPacket{TransactionID: 2, EntityID: 500},
		&v777.PlayC2SInteractPacket{EntityID: 500, Hand: v777.HandMain, UsingSecondaryAction: true},
		&v777.PlayC2SKeepAlivePacket{KeepAliveID: 999},
		&v777.PlayC2SLockDifficultyPacket{Locked: true},
		&v777.PlayC2SMovePlayerPosPacket{X: 1, Y: 64, Z: 2, Flags: v777.MoveFlagOnGround},
		&v777.PlayC2SMovePlayerPosRotPacket{X: 1, Y: 64, Z: 2, YRot: 90, XRot: 10, Flags: v777.MoveFlagOnGround | v777.MoveFlagHorizontalCollision},
		&v777.PlayC2SMovePlayerRotPacket{YRot: 180, XRot: -20, Flags: 0},
		&v777.PlayC2SMovePlayerStatusOnlyPacket{Flags: v777.MoveFlagOnGround},
		&v777.PlayC2SMoveVehiclePacket{PosRot: v777.PositionAndRotation{Pos: v777.Vec3{X: 10, Y: 64, Z: 10}, Yaw: 45, Pitch: 0}, OnGround: true},
		&v777.PlayC2SPaddleBoatPacket{Left: true, Right: false},
		&v777.PlayC2SPickItemFromBlockPacket{Pos: java.Position{X: 5, Y: 63, Z: -5}, IncludeData: true},
		&v777.PlayC2SPickItemFromEntityPacket{EntityID: 500, IncludeData: false},
		&v777.PlayC2SPingRequestPacket{Time: 12345},
		&v777.PlayC2SPlayerAbilitiesPacket{Flags: 0x02},
		&v777.PlayC2SPlayerCommandPacket{EntityID: 77, Action: v777.CmdStartSprinting, Data: 0},
		&v777.PlayC2SPlayerInputPacket{Flags: v777.InputForward | v777.InputJump | v777.InputSprint},
		&v777.PlayC2SPlayerLoadedPacket{},
		&v777.PlayC2SPongPacket{Parameter: -1},
		&v777.PlayC2SRenameItemPacket{Name: "Sword"},
		&v777.PlayC2SResourcePackPacket{UUID: testUUID(10), Action: 0},
		&v777.PlayC2SSeenAdvancementsPacket{Action: 0, Tab: "minecraft:nether/root"},
		&v777.PlayC2SSelectTradePacket{Item: 2},
		&v777.PlayC2SSetBeaconPacket{Primary: java.Some[int32](0), Secondary: java.None[int32]()},
		&v777.PlayC2SSetCarriedItemPacket{Slot: 3},
		&v777.PlayC2STeleportToEntityPacket{UUID: testUUID(6)},
		&v777.PlayC2SUseItemOnPacket{Hand: v777.HandMain, Hit: v777.BlockHitResult{Pos: java.Position{X: 1, Y: 63, Z: 1}, Direction: 1, CursorX: 0.5, CursorY: 1.0, CursorZ: 0.5, Inside: false, WorldBorderHit: true}, Sequence: 8},
		&v777.PlayC2SUseItemPacket{Hand: v777.HandOff, Sequence: 9, YRot: 90, XRot: -45},
		&v777.PlayC2SCustomClickActionPacket{ActionID: "adamant:btn", Payload: java.None[any]()},
	}

	for _, pk := range sameWire {
		var w java.Writer
		pk.Encode(&w)

		got777, err := V777.DecodePacket(StatePlay, pk.ID(), w.B)
		if err != nil || !reflect.DeepEqual(got777, pk) {
			t.Fatalf("v777 decode %T (id=0x%02X) = (%+v, %v)", pk, pk.ID(), got777, err)
		}

		legacyID := pk.ID()
		if legacyID >= 0x2F && legacyID <= 0x3E {
			legacyID--
		}
		for _, c := range []*Codec{V775, V776} {
			got, err := c.DecodePacket(StatePlay, legacyID, w.B)
			if err != nil || !reflect.DeepEqual(got, pk) {
				t.Fatalf("v%d decode %T (wire=0x%02X -> 0x%02X) = (%+v, %v)", c.Number, pk, legacyID, pk.ID(), got, err)
			}
		}
	}

	// Verify the remaining 5 modeled Play C2S packets also decode cleanly in v777.
	delta777 := []v777.Packet{
		&v777.PlayC2SAcceptTeleportationPacket{IDField: 5, PosRot: v777.PositionAndRotation{Pos: v777.Vec3{X: 1, Y: 64, Z: 2}, Yaw: 90, Pitch: 0}},
		&v777.PlayC2SPlayerActionPacket{Action: v777.ActionChangeDestroyDir, Pos: java.Position{X: 3, Y: 64, Z: 3}, Direction: 1, Sequence: 4},
		&v777.PlayC2SPunchPacket{},
		&v777.PlayC2SSetCreativeModeSlotPacket{SlotNum: 36, Item: v777.ItemStack{Count: 1, ItemID: 1}},
		&v777.PlayC2SSignUpdatePacket{Pos: java.Position{X: 1, Y: 65, Z: 1}, Lines: [4]string{"a", "b", "c", "d"}, Slot: v777.SignSlotBack},
	}
	for _, pk := range delta777 {
		var w java.Writer
		pk.Encode(&w)
		got, err := V777.DecodePacket(StatePlay, pk.ID(), w.B)
		if err != nil || !reflect.DeepEqual(got, pk) {
			t.Fatalf("v777 delta decode %T = (%+v, %v)", pk, got, err)
		}
	}
}

func TestLegacyLightDataAndFilterMaskBitSet(t *testing.T) {
	light := v777.LightData{
		SkyYMask:      []int64{0x05},
		BlockYMask:    []int64{0x03},
		EmptySkyMask:  []int64{0x02},
		EmptyBlockMsk: []int64{0x04},
		SkyUpdates:    [][]byte{bytes.Repeat([]byte{0x11}, 2048), bytes.Repeat([]byte{0x22}, 2048)},
		BlockUpdates:  [][]byte{bytes.Repeat([]byte{0x33}, 2048), bytes.Repeat([]byte{0x44}, 2048)},
	}
	chunkPk := &v777.PlayS2CLevelChunkWithLightPacket{
		X:         3,
		Z:         -4,
		ChunkData: v777.ChunkData{},
		LightData: light,
	}
	lightPk := &v777.PlayS2CLightUpdatePacket{
		X:         3,
		Z:         -4,
		LightData: light,
	}
	for _, c := range []*Codec{V775, V776, V777} {
		byteBitSet := c.Number >= 777
		_, cb, send, err := c.EncodePacket(StatePlay, chunkPk)
		if err != nil || !send {
			t.Fatalf("v%d encode chunk: send=%v err=%v", c.Number, send, err)
		}
		cr := java.NewReader(cb)
		var gotChunk v777.PlayS2CLevelChunkWithLightPacket
		gotChunk.DecodeWith(cr, byteBitSet)
		if cr.Err() != nil || cr.Len() != 0 || !reflect.DeepEqual(gotChunk.LightData, light) {
			t.Fatalf("v%d chunk light roundtrip err=%v rem=%d", c.Number, cr.Err(), cr.Len())
		}

		_, lb, send, err := c.EncodePacket(StatePlay, lightPk)
		if err != nil || !send {
			t.Fatalf("v%d encode light: send=%v err=%v", c.Number, send, err)
		}
		lr := java.NewReader(lb)
		gotX, gotZ := lr.VarInt(), lr.VarInt()
		gotLight := v777.DecodeLightDataWith(lr, byteBitSet)
		if lr.Err() != nil || lr.Len() != 0 || gotX != 3 || gotZ != -4 || !reflect.DeepEqual(gotLight, light) {
			t.Fatalf("v%d light update roundtrip (%d,%d) err=%v rem=%d", c.Number, gotX, gotZ, lr.Err(), lr.Len())
		}
	}

	chatPk := &v777.PlayS2CPlayerChatPacket{
		Sender:     testUUID(1),
		BodySalt:   1,
		FilterMask: v777.FilterMask{Type: 2, Mask: []int64{0x05}},
		ChatType:   v777.ChatTypeBound{Name: "a"},
	}
	_, b777, send777, err777 := V777.EncodePacket(StatePlay, chatPk)
	if err777 != nil || !send777 {
		t.Fatalf("v777 encode chat: send=%v err=%v", send777, err777)
	}
	cr777 := java.NewReader(b777)
	var gotChat v777.PlayS2CPlayerChatPacket
	gotChat.Decode(cr777)
	if cr777.Err() != nil || cr777.Len() != 0 || !reflect.DeepEqual(gotChat.FilterMask, chatPk.FilterMask) {
		t.Fatalf("v777 chat roundtrip err=%v rem=%d mask=%+v", cr777.Err(), cr777.Len(), gotChat.FilterMask)
	}
	for _, c := range []*Codec{V775, V776} {
		id, bLeg, send, err := c.EncodePacket(StatePlay, chatPk)
		if err != nil || !send || id != 0x41 {
			t.Fatalf("v%d encode chat: id=0x%02X send=%v err=%v", c.Number, id, send, err)
		}
		if diff := len(bLeg) - len(b777); diff != 7 {
			t.Fatalf("v%d chat FilterMask BitSet delta = %d bytes, want 7 (long[1] vs byte[1])", c.Number, diff)
		}
		lr := java.NewReader(bLeg)
		var decodedLegacy v777.PlayS2CPlayerChatPacket
		decodedLegacy.DecodeWith(lr, false)
		if lr.Err() != nil || lr.Len() != 0 || !reflect.DeepEqual(decodedLegacy.FilterMask, chatPk.FilterMask) {
			t.Fatalf("v%d chat legacy decode err=%v rem=%d mask=%+v", c.Number, lr.Err(), lr.Len(), decodedLegacy.FilterMask)
		}
	}
}

func BenchmarkCodecWritePacket(b *testing.B) {
	pk := &v777.PlayS2CMoveEntityPosRotPacket{
		EntityID: 42,
		Delta:    v777.VecDelta{XA: 120, YA: -32, ZA: 64},
		YRot:     45,
		XRot:     -15,
		OnGround: true,
	}
	for _, tc := range []struct {
		name string
		c    *Codec
	}{
		{"V777", V777},
		{"V775", V775},
	} {
		b.Run(tc.name, func(b *testing.B) {
			srv, cli := net.Pipe()
			done := make(chan struct{})
			go func() {
				defer close(done)
				var buf [4096]byte
				for {
					if _, err := cli.Read(buf[:]); err != nil {
						return
					}
				}
			}()
			sc := java.NewConn(srv)
			b.Cleanup(func() {
				_ = sc.Close()
				_ = cli.Close()
				<-done
			})
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := tc.c.WritePacket(sc, StatePlay, pk); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
		})
	}
}

func TestBundleAndRecipesAcrossCodecs(t *testing.T) {
	// PlayC2SBundleItemSelectedPacket decodes on wire ID 0x03 across all 5 protocols (775–779).
	var bw java.Writer
	(&v777.PlayC2SBundleItemSelectedPacket{SlotIndex: 36, SelectedItemIndex: 1}).Encode(&bw)
	for _, c := range All() {
		got, err := c.DecodePacket(StatePlay, v777.PlayC2SBundleItemSelected, bw.B)
		want := &v777.PlayC2SBundleItemSelectedPacket{SlotIndex: 36, SelectedItemIndex: 1}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("v%d BundleItemSelected decode = (%+v, %v), want %+v", c.Number, got, err, want)
		}
	}

	// BundleContents component ID mapping on V775/V776 (50 -> 52) including delimited SetCreativeModeSlot
	// and nested PotionContents (51 -> 53).
	if got := mapComponent775776(50); got != v777.ComponentBundleContents {
		t.Fatalf("mapComponent775776(50) = %d, want %d", got, v777.ComponentBundleContents)
	}
	bundle775 := v777.ItemStack{
		ItemID: 900,
		Count:  1,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{
				TypeID: 50,
				Value: []v777.ItemStack{{
					ItemID: 100,
					Count:  1,
					Patch: v777.DataComponentPatch{
						Added: []v777.DataComponent{{TypeID: 51, Value: v777.PotionContents{Potion: java.Some[int32](7)}}},
					},
				}},
			}},
		},
	}
	var cw java.Writer
	cw.Int16(36)
	v777.EncodeItemStackWith(&cw, bundle775, true, mapComponent775776)
	for _, c := range []*Codec{V775, V776} {
		got, err := c.DecodePacket(StatePlay, 0x38, cw.B)
		if err != nil {
			t.Fatalf("v%d creative bundle decode err=%v", c.Number, err)
		}
		cs := got.(*v777.PlayC2SSetCreativeModeSlotPacket)
		if !reflect.DeepEqual(cs.Item, bundle775) {
			t.Fatalf("v%d creative bundle mismatch:\n got: %#v\nwant: %#v", c.Number, cs.Item, bundle775)
		}
	}

	// PlayS2CUpdateRecipesPacket wire ID and nested component translation on 775/776/777.
	recipes := &v777.PlayS2CUpdateRecipesPacket{
		PropertySets: []v777.RecipePropertySet{{Key: "minecraft:furnace_input", Items: []int32{1, 2}}},
		StonecutterRecipes: []v777.StonecutterRecipeDisplay{{
			Input: v777.RecipeIngredient{Items: []int32{10}},
			Result: v777.SlotDisplay{
				TypeID: v777.SlotDisplayItemStack,
				Stack:  bundle775,
			},
		}},
	}
	for _, tc := range []struct {
		c      *Codec
		wantID int32
		mapper func(int32) int32
	}{
		{V775, 0x85, mapComponent775776},
		{V776, 0x85, mapComponent775776},
	} {
		id, body, send, err := tc.c.EncodePacket(StatePlay, recipes)
		if err != nil || !send || id != tc.wantID {
			t.Fatalf("v%d UpdateRecipes = (%#x, %v, %v), want %#x", tc.c.Number, id, send, err, tc.wantID)
		}
		r := java.NewReader(body)
		var dec v777.PlayS2CUpdateRecipesPacket
		dec.DecodeWith(r, tc.mapper)
		if r.Err() != nil || r.Len() != 0 || !reflect.DeepEqual(&dec, recipes) {
			t.Fatalf("v%d UpdateRecipes decode err=%v rem=%d\n got: %#v\nwant: %#v", tc.c.Number, r.Err(), r.Len(), &dec, recipes)
		}
	}
	recipes777 := &v777.PlayS2CUpdateRecipesPacket{
		PropertySets: recipes.PropertySets,
		StonecutterRecipes: []v777.StonecutterRecipeDisplay{{
			Input:  v777.RecipeIngredient{Tag: "minecraft:logs"},
			Result: v777.SlotDisplay{TypeID: v777.SlotDisplayItem, ItemID: 42},
		}},
	}
	id777, body777, send777, err777 := V777.EncodePacket(StatePlay, recipes777)
	if err777 != nil || !send777 || id777 != v777.PlayS2CUpdateRecipes {
		t.Fatalf("v777 UpdateRecipes = (%#x, %v, %v)", id777, send777, err777)
	}
	r777 := java.NewReader(body777)
	var dec777 v777.PlayS2CUpdateRecipesPacket
	dec777.Decode(r777)
	if r777.Err() != nil || r777.Len() != 0 || !reflect.DeepEqual(&dec777, recipes777) {
		t.Fatalf("v777 UpdateRecipes decode err=%v rem=%d", r777.Err(), r777.Len())
	}
}

func TestChargedProjectilesAcross775To777(t *testing.T) {
	if got := mapComponent775776(49); got != v777.ComponentChargedProjectiles {
		t.Fatalf("mapComponent775776(49) = %d, want %d", got, v777.ComponentChargedProjectiles)
	}

	xbow775 := v777.ItemStack{
		ItemID: 1120,
		Count:  1,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{
				TypeID: 49, // minecraft:charged_projectiles in 775/776
				Value: []v777.ItemStack{{
					ItemID: 1121,
					Count:  1,
					Patch: v777.DataComponentPatch{
						Added: []v777.DataComponent{{TypeID: 51, Value: v777.PotionContents{Potion: java.Some[int32](7)}}},
					},
				}},
			}},
		},
	}
	xbow777 := v777.ItemStack{
		ItemID: 1120,
		Count:  1,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{
				TypeID: v777.ComponentChargedProjectiles,
				Value: []v777.ItemStack{{
					ItemID: 1121,
					Count:  1,
					Patch: v777.DataComponentPatch{
						Added: []v777.DataComponent{{TypeID: v777.ComponentPotionContents, Value: v777.PotionContents{Potion: java.Some[int32](7)}}},
					},
				}},
			}},
		},
	}

	var cw775 java.Writer
	cw775.Int16(36)
	v777.EncodeItemStackWith(&cw775, xbow775, true, mapComponent775776)
	for _, c := range []*Codec{V775, V776} {
		// Delimited creative slot decode.
		got, err := c.DecodePacket(StatePlay, 0x38, cw775.B)
		if err != nil {
			t.Fatalf("v%d creative charged_projectiles decode err=%v", c.Number, err)
		}
		cs := got.(*v777.PlayC2SSetCreativeModeSlotPacket)
		if !reflect.DeepEqual(cs.Item, xbow775) {
			t.Fatalf("v%d creative charged_projectiles mismatch:\n got: %#v\nwant: %#v", c.Number, cs.Item, xbow775)
		}

		// Non-delimited ContainerSetSlot encode + decode.
		_, b, send, err := c.EncodePacket(StatePlay, &v777.PlayS2CContainerSetSlotPacket{ContainerID: 0, StateID: 1, Slot: 36, Item: xbow775})
		if err != nil || !send {
			t.Fatalf("v%d slot charged_projectiles encode err=%v send=%v", c.Number, err, send)
		}
		r := java.NewReader(b)
		_, _, _ = r.VarInt(), r.VarInt(), r.Int16()
		dec := v777.DecodeItemStackWith(r, false, mapComponent775776)
		if r.Err() != nil || r.Len() != 0 || !reflect.DeepEqual(dec, xbow775) {
			t.Fatalf("v%d slot charged_projectiles decode err=%v rem=%d\n got: %#v\nwant: %#v", c.Number, r.Err(), r.Len(), dec, xbow775)
		}
	}

	// Canonical v777 round-trip.
	var cw777 java.Writer
	cw777.Int16(36)
	v777.EncodeItemStackWith(&cw777, xbow777, true, nil)
	got777, err := V777.DecodePacket(StatePlay, v777.PlayC2SSetCreativeModeSlot, cw777.B)
	if err != nil {
		t.Fatalf("v777 creative charged_projectiles decode err=%v", err)
	}
	if !reflect.DeepEqual(got777.(*v777.PlayC2SSetCreativeModeSlotPacket).Item, xbow777) {
		t.Fatalf("v777 creative charged_projectiles mismatch")
	}
	_, b777, send777, err777 := V777.EncodePacket(StatePlay, &v777.PlayS2CContainerSetSlotPacket{ContainerID: 0, StateID: 1, Slot: 36, Item: xbow777})
	if err777 != nil || !send777 {
		t.Fatalf("v777 slot charged_projectiles encode err=%v send=%v", err777, send777)
	}
	r777 := java.NewReader(b777)
	_, _, _ = r777.VarInt(), r777.VarInt(), r777.Int16()
	dec777 := v777.DecodeItemStackWith(r777, false, nil)
	if r777.Err() != nil || r777.Len() != 0 || !reflect.DeepEqual(dec777, xbow777) {
		t.Fatalf("v777 slot charged_projectiles decode err=%v rem=%d", r777.Err(), r777.Len())
	}
}
