package codec

import (
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

func TestV264WireIDShifts(t *testing.T) {
	for _, c := range []*Codec{V778, V779} {
		if id, ok := c.WireID(StateLogin, LoginS2CApplyOptions); !ok || id != 0x06 {
			t.Errorf("v%d Login ApplyOptions = (%#x, %v)", c.Number, id, ok)
		}
		if id, ok := c.WireID(StateConfig, ConfigS2CCommands); !ok || id != 0x15 {
			t.Errorf("v%d Config Commands = (%#x, %v)", c.Number, id, ok)
		}
		for _, tc := range []struct{ in, want int32 }{{0, 0}, {1, 1}, {2, 3}, {v777.PlayS2CShowDialog, v777.PlayS2CShowDialog + 1}} {
			if id, ok := c.WireID(StatePlay, tc.in); !ok || id != tc.want {
				t.Errorf("v%d Play wireID(%#x) = (%#x, %v), want %#x", c.Number, tc.in, id, ok, tc.want)
			}
		}
	}
}

func TestV264PacketTranslations(t *testing.T) {
	// PlayS2CRespawn omits HashedSeed and IsDebug.
	resp := &v777.PlayS2CRespawnPacket{
		CommonPlayerSpawnInfo: v777.CommonPlayerSpawnInfo{
			DimensionTypeID: 1,
			Dimension:       "minecraft:overworld",
			HashedSeed:      0x0102030405060708,
			GameType:        0,
			IsDebug:         true,
			IsFlat:          true,
			PortalCooldown:  3,
			SeaLevel:        63,
		},
		DataToKeep: 2,
	}
	id, body, send, err := V778.EncodePacket(StatePlay, resp)
	if err != nil || !send || id != resp.ID()+1 {
		t.Fatalf("Respawn encode = (%#x, %v, %v)", id, send, err)
	}
	r := java.NewReader(body)
	if dimType := r.VarInt(); dimType != 1 {
		t.Fatalf("dimType = %d", dimType)
	}
	if dim := r.String(); dim != "minecraft:overworld" {
		t.Fatalf("dim = %q", dim)
	}
	if gt := r.VarInt(); gt != 0 {
		t.Fatalf("gameType = %d", gt)
	}
	if prev := v777.ReadOptionalVarInt(r); prev.Set {
		t.Fatalf("prev = %+v", prev)
	}
	if flat := r.Bool(); !flat {
		t.Fatalf("isFlat = %v", flat)
	}
	if hasDeath := r.Bool(); hasDeath {
		t.Fatalf("hasDeath = %v", hasDeath)
	}
	if pc := r.VarInt(); pc != 3 {
		t.Fatalf("portalCooldown = %d", pc)
	}
	if sea := r.VarInt(); sea != 63 {
		t.Fatalf("seaLevel = %d", sea)
	}
	if dtk := r.Byte(); dtk != 2 {
		t.Fatalf("dataToKeep = %d", dtk)
	}
	if r.Err() != nil || r.Len() != 0 {
		t.Fatalf("Respawn trailing=%d err=%v", r.Len(), r.Err())
	}

	// Transfer appends VarInt(0) empty properties map.
	_, tbody, send, err := V779.EncodePacket(StatePlay, &v777.PlayS2CTransferPacket{Host: "example.com", Port: 25565})
	if err != nil || !send {
		t.Fatalf("Transfer encode failed: %v", err)
	}
	tr := java.NewReader(tbody)
	if tr.String() != "example.com" || tr.VarInt() != 25565 || tr.VarInt() != 0 || tr.Err() != nil || tr.Len() != 0 {
		t.Fatalf("Transfer decode mismatch: err=%v rem=%d", tr.Err(), tr.Len())
	}

	// Commands encodes minecraft:word (62) with NO StringMode varint,
	// vec3 (61) with centerCorrect=true, time (58) with MinMaxBounds<Int>,
	// score_holder (48) with bool, and customSuggestion as VarInt registry ID.
	cmdPk := &v777.PlayS2CCommandsPacket{
		Entries: []v777.CommandNodeEntry{
			{Flags: v777.CmdNodeRoot, Children: []int32{1, 2, 3, 4}},
			{Flags: v777.CmdNodeArgument | v777.CmdFlagExecutable, Name: "msg", Argument: v777.CommandArgumentProperties{ParserID: 62}},
			{Flags: v777.CmdNodeArgument | v777.CmdFlagCustomSuggestions, Name: "target", Argument: v777.CommandArgumentProperties{ParserID: 12, EntityFlag: 0x03}, SuggestionsType: "minecraft:ask_server"},
			{Flags: v777.CmdNodeArgument, Name: "pos", Argument: v777.CommandArgumentProperties{ParserID: 61}},
			{Flags: v777.CmdNodeArgument, Name: "dur", Argument: v777.CommandArgumentProperties{ParserID: 58, NumberFlag: 1, MinInt: 20}},
		},
		RootIndex: 0,
	}
	_, cbody, send, err := V778.EncodePacket(StatePlay, cmdPk)
	if err != nil || !send {
		t.Fatalf("Commands encode failed: %v", err)
	}
	cr := java.NewReader(cbody)
	if cr.VarInt() != 5 {
		t.Fatalf("expected 5 nodes")
	}
	_ = cr.Byte() // root flags
	_ = java.ReadSlice(cr, 16, (*java.Reader).VarInt)
	// Node 1: word
	_ = cr.Byte()
	_ = java.ReadSlice(cr, 16, (*java.Reader).VarInt)
	if name, pid := cr.String(), cr.VarInt(); name != "msg" || pid != 62 {
		t.Fatalf("word node = (%q, %d), want (msg, 62)", name, pid)
	}
	// Node 2: entity with ask_server VarInt(0)
	_ = cr.Byte()
	_ = java.ReadSlice(cr, 16, (*java.Reader).VarInt)
	if name, pid, ef, sg := cr.String(), cr.VarInt(), cr.Byte(), cr.VarInt(); name != "target" || pid != 12 || ef != 0x03 || sg != 0 {
		t.Fatalf("entity node = (%q, %d, %d, %d)", name, pid, ef, sg)
	}
	// Node 3: vec3 with centerCorrect=true
	_ = cr.Byte()
	_ = java.ReadSlice(cr, 16, (*java.Reader).VarInt)
	if name, pid, cc := cr.String(), cr.VarInt(), cr.Bool(); name != "pos" || pid != 61 || !cc {
		t.Fatalf("vec3 node = (%q, %d, %v)", name, pid, cc)
	}
	// Node 4: time with MinMaxBounds<Int>
	_ = cr.Byte()
	_ = java.ReadSlice(cr, 16, (*java.Reader).VarInt)
	if name, pid, tf, tmin := cr.String(), cr.VarInt(), cr.Byte(), cr.Int32(); name != "dur" || pid != 58 || tf != 1 || tmin != 20 {
		t.Fatalf("time node = (%q, %d, %d, %d)", name, pid, tf, tmin)
	}
	if root := cr.VarInt(); root != 0 || cr.Err() != nil || cr.Len() != 0 {
		t.Fatalf("Commands trailing=%d root=%d err=%v", cr.Len(), root, cr.Err())
	}

	// ConfigS2CCommands (0x15) uses the same 26.4 wire format.
	cfgID, cfgBody, send, err := V779.EncodePacket(StateConfig, &ConfigCommands264Packet{PlayS2CCommandsPacket: *cmdPk})
	if err != nil || !send || cfgID != ConfigS2CCommands || len(cfgBody) != len(cbody) {
		t.Fatalf("ConfigCommands264Packet = (%#x, len=%d, %v, %v), want (%#x, len=%d)", cfgID, len(cfgBody), send, err, ConfigS2CCommands, len(cbody))
	}
}

func TestV264AddEntityMotionPacket(t *testing.T) {
	pk := &PlayS2CAddEntityMotionPacket{EntityID: 42, Impulse: v777.Vec3{X: 0.5, Y: 1.0, Z: -0.25}}
	for _, c := range []*Codec{V778, V779} {
		id, body, send, err := c.EncodePacket(StatePlay, pk)
		if err != nil || !send || id != PlayS2CAddEntityMotion {
			t.Fatalf("v%d AddEntityMotion = (%#x, %v, %v), want %#x", c.Number, id, send, err, PlayS2CAddEntityMotion)
		}
		var dec PlayS2CAddEntityMotionPacket
		r := java.NewReader(body)
		dec.Decode(r)
		if r.Err() != nil || r.Len() != 0 || dec.EntityID != 42 {
			t.Fatalf("v%d AddEntityMotion decode = (%+v, err=%v, rem=%d)", c.Number, dec, r.Err(), r.Len())
		}
		if dec.Impulse.X < 0.49 || dec.Impulse.X > 0.51 || dec.Impulse.Y < 0.99 || dec.Impulse.Y > 1.01 {
			t.Fatalf("v%d AddEntityMotion impulse = %+v", c.Number, dec.Impulse)
		}
	}
}

func TestV264LevelParticlesAndExplode(t *testing.T) {
	// LevelParticles: ParticleOptions FIRST, Count as VarInt, RandomizationType LAST.
	lp := &v777.PlayS2CLevelParticlesPacket{
		Particle:          v777.ParticleOptions{TypeID: 21, Color: 0x112233, Scale: 1.5}, // dust
		OverrideLimiter:   true,
		AlwaysShow:        false,
		X:                 1,
		Y:                 64,
		Z:                 2,
		XDist:             0.1,
		YDist:             0.2,
		ZDist:             0.3,
		XMaxSpeed:         0.4,
		YMaxSpeed:         0.5,
		ZMaxSpeed:         0.6,
		Count:             200, // >127 distinguishes VarInt from Int32
		RandomizationType: 2,
	}
	for _, c := range []*Codec{V778, V779} {
		id, body, send, err := c.EncodePacket(StatePlay, lp)
		if err != nil || !send || id != v777.PlayS2CLevelParticles+1 {
			t.Fatalf("v%d LevelParticles = (%#x, %v, %v)", c.Number, id, send, err)
		}
		r := java.NewReader(body)
		part := v777.DecodeParticleOptionsWith(r, mapParticle778, mapComponent778779)
		if part.TypeID != 21 || part.Color != 0x112233 || part.Scale != 1.5 {
			t.Fatalf("v%d LevelParticles particle = %+v", c.Number, part)
		}
		if !r.Bool() || r.Bool() {
			t.Fatalf("v%d LevelParticles flags mismatch", c.Number)
		}
		_, _, _ = r.Float64(), r.Float64(), r.Float64()
		_, _, _ = r.Float32(), r.Float32(), r.Float32()
		_, _, _ = r.Float32(), r.Float32(), r.Float32()
		if cnt, rt := r.VarInt(), r.VarInt(); cnt != 200 || rt != 2 {
			t.Fatalf("v%d LevelParticles (count=%d, rand=%d), want (200, 2)", c.Number, cnt, rt)
		}
		if r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d LevelParticles trailing=%d err=%v", c.Number, r.Len(), r.Err())
		}
	}

	// Explode: Optional<ParticleOptions>, Optional<Holder<SoundEvent>>, WeightedList, no PlayerKnockback/PlaySound.
	expWithSound := &v777.PlayS2CExplodePacket{
		Center:            v777.Vec3{X: 1, Y: 64, Z: 2},
		Radius:            4,
		BlockCount:        5,
		PlayerKnockback:   java.Some(v777.Vec3{X: 9, Y: 9, Z: 9}),
		ExplosionParticle: v777.ParticleOptions{TypeID: 53, Color: 0xFFFFFF}, // flash (53 in 26.4 -> 52 in v777)
		ExplosionSound:    v777.SoundEventHolder{ID: 12},
		BlockParticles: []v777.WeightedExplosionParticle{{
			Particle: v777.ParticleOptions{TypeID: 37, BlockState: 10}, // falling_dust (37 in 26.4 -> 36 in v777)
			Scaling:  0.5,
			Speed:    1.25,
			Weight:   3,
		}},
		PlaySound: true,
	}
	id, body, send, err := V779.EncodePacket(StatePlay, expWithSound)
	if err != nil || !send || id != v777.PlayS2CExplode+1 {
		t.Fatalf("v779 Explode = (%#x, %v, %v)", id, send, err)
	}
	r := java.NewReader(body)
	_ = v777.DecodeVec3(r)
	if r.Float32() != 4 || r.Int32() != 5 {
		t.Fatalf("Explode radius/blockCount mismatch")
	}
	if !r.Bool() {
		t.Fatalf("expected explosionParticle present")
	}
	if p := v777.DecodeParticleOptionsWith(r, mapParticle778, mapComponent778779); p.TypeID != 53 || p.Color != 0xFFFFFF {
		t.Fatalf("Explode particle = %+v", p)
	}
	if !r.Bool() {
		t.Fatalf("expected explosionSound present")
	}
	if s := v777.DecodeSoundEventHolder(r); s.ID != 12 {
		t.Fatalf("Explode sound = %+v", s)
	}
	if n := r.VarInt(); n != 1 {
		t.Fatalf("Explode blockParticles len = %d", n)
	}
	if bp := v777.DecodeParticleOptionsWith(r, mapParticle778, mapComponent778779); bp.TypeID != 37 || bp.BlockState != 10 {
		t.Fatalf("Explode blockParticle = %+v", bp)
	}
	if r.Float32() != 0.5 || r.Float32() != 1.25 || r.VarInt() != 3 || r.Err() != nil || r.Len() != 0 {
		t.Fatalf("Explode trailing=%d err=%v", r.Len(), r.Err())
	}

	// Explode with PlaySound=false omits explosionSound payload.
	expSilent := *expWithSound
	expSilent.PlaySound = false
	_, sbody, send, err := V778.EncodePacket(StatePlay, &expSilent)
	if err != nil || !send {
		t.Fatalf("v778 silent Explode failed: %v", err)
	}
	sr := java.NewReader(sbody)
	_ = v777.DecodeVec3(sr)
	_, _ = sr.Float32(), sr.Int32()
	if !sr.Bool() {
		t.Fatalf("expected silent Explode particle present")
	}
	_ = v777.DecodeParticleOptionsWith(sr, mapParticle778, mapComponent778779)
	if sr.Bool() {
		t.Fatalf("expected silent Explode sound absent")
	}
	if sr.VarInt() != 1 {
		t.Fatalf("expected 1 block particle")
	}

	// ServerboundSetGameRulePacket (0x3A) is safely ignored on both 778 and 779.
	for _, c := range []*Codec{V778, V779} {
		if pk, err := c.DecodePacket(StatePlay, v777.PlayC2SSetGameRule, []byte{0x00}); pk != nil || err != nil {
			t.Fatalf("v%d SetGameRule = (%+v, %v), want (nil, nil)", c.Number, pk, err)
		}
	}
}

func TestV264ComponentMapping(t *testing.T) {
	if mapComponent778779(0) != 0 || mapComponent778779(44) != 44 {
		t.Fatalf("expected components < 45 unchanged")
	}
	if mapComponent778779(45) != -1 {
		t.Fatalf("expected dispense_behavior (45) skipped")
	}
	if mapComponent778779(46) != 45 || mapComponent778779(122) != 121 {
		t.Fatalf("expected components >= 46 shifted by -1")
	}
}

func TestV264SetEntityDataParticle83And84(t *testing.T) {
	pk := &v777.PlayS2CSetEntityDataPacket{
		EntityID: 7,
		Items: []v777.EntityDataEntry{
			{Index: 1, Serializer: v777.SerParticle, Value: v777.ParticleOptions{TypeID: 83}},
			{Index: 2, Serializer: v777.SerParticle, Value: v777.ParticleOptions{TypeID: 84}},
			{Index: 3, Serializer: v777.SerParticles, Value: []v777.ParticleOptions{
				{TypeID: 0},
				{TypeID: 83},
				{TypeID: 84},
			}},
		},
	}
	for _, c := range []*Codec{V778, V779} {
		id, body, send, err := c.EncodePacket(StatePlay, pk)
		if err != nil || !send || id != v777.PlayS2CSetEntityData+1 {
			t.Fatalf("v%d SetEntityData = (%#x, %v, %v)", c.Number, id, send, err)
		}
		r := java.NewReader(body)
		if eid := r.VarInt(); eid != 7 {
			t.Fatalf("v%d EntityID = %d, want 7", c.Number, eid)
		}
		// Entry 1: SerParticle(83) + float32(0.5)
		if idx, ser, tid, f := r.Byte(), r.VarInt(), r.VarInt(), r.Float32(); idx != 1 || ser != v777.SerParticle || tid != 83 || f != 0.5 {
			t.Fatalf("v%d entry1 = (%d, %d, %d, %v), want (1, %d, 83, 0.5)", c.Number, idx, ser, tid, f, v777.SerParticle)
		}
		// Entry 2: SerParticle(84) + float32(0.5)
		if idx, ser, tid, f := r.Byte(), r.VarInt(), r.VarInt(), r.Float32(); idx != 2 || ser != v777.SerParticle || tid != 84 || f != 0.5 {
			t.Fatalf("v%d entry2 = (%d, %d, %d, %v), want (2, %d, 84, 0.5)", c.Number, idx, ser, tid, f, v777.SerParticle)
		}
		// Entry 3: SerParticles([0, 83+0.5, 84+0.5])
		if idx, ser, n := r.Byte(), r.VarInt(), r.VarInt(); idx != 3 || ser != v777.SerParticles || n != 3 {
			t.Fatalf("v%d entry3 header = (%d, %d, %d)", c.Number, idx, ser, n)
		}
		if tid := r.VarInt(); tid != 0 {
			t.Fatalf("v%d entry3[0] = %d, want 0", c.Number, tid)
		}
		if tid, f := r.VarInt(), r.Float32(); tid != 83 || f != 0.5 {
			t.Fatalf("v%d entry3[1] = (%d, %v), want (83, 0.5)", c.Number, tid, f)
		}
		if tid, f := r.VarInt(), r.Float32(); tid != 84 || f != 0.5 {
			t.Fatalf("v%d entry3[2] = (%d, %v), want (84, 0.5)", c.Number, tid, f)
		}
		if term := r.Byte(); term != 0xFF || r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d SetEntityData term=%#x rem=%d err=%v", c.Number, term, r.Len(), r.Err())
		}
	}
}

func TestAddEntityMotionGuardedOnPre264(t *testing.T) {
	pk := &PlayS2CAddEntityMotionPacket{EntityID: 99, Impulse: v777.Vec3{X: 0.1, Y: 0.2, Z: 0.3}}
	for _, c := range []*Codec{V775, V776, V777} {
		id, body, send, err := c.EncodePacket(StatePlay, pk)
		if err != nil || send || id != 0 || len(body) != 0 {
			t.Fatalf("v%d AddEntityMotion = (id=%#x, len=%d, send=%v, err=%v), want skipped (0, 0, false, nil)",
				c.Number, id, len(body), send, err)
		}
	}
	for _, c := range []*Codec{V778, V779} {
		if _, _, send, err := c.EncodePacket(StateLogin, pk); err == nil || send {
			t.Fatalf("v%d AddEntityMotion in StateLogin should fail, got send=%v err=%v", c.Number, send, err)
		}
		if _, _, send, err := c.EncodePacket(StateConfig, pk); err == nil || send {
			t.Fatalf("v%d AddEntityMotion in StateConfig should fail, got send=%v err=%v", c.Number, send, err)
		}
	}
}

func TestV264EntityPositionSyncYHeadRot(t *testing.T) {
	pk := &v777.PlayS2CEntityPositionSyncPacket{
		EntityID: 55,
		Position: v777.PositionPath{
			Type:        1,
			EndPosition: v777.Vec3{X: 3, Y: 64, Z: 5},
			Steps:       []v777.PositionStep{{Pos: v777.Vec3{X: 3, Y: 64, Z: 5}, TickOffset: 2}},
		},
		YRot:     90,
		XRot:     -12.5,
		YHeadRot: 145.25,
		OnGround: true,
	}
	for _, c := range []*Codec{V778, V779} {
		id, body, send, err := c.EncodePacket(StatePlay, pk)
		if err != nil || !send || id != v777.PlayS2CEntityPositionSync+1 {
			t.Fatalf("v%d EntityPositionSync = (%#x, %v, %v), want %#x", c.Number, id, send, err, v777.PlayS2CEntityPositionSync+1)
		}
		r := java.NewReader(body)
		eid := r.VarInt()
		pos := v777.DecodePositionPath(r)
		yRot := r.Float32()
		xRot := r.Float32()
		yHeadRot := r.Float32()
		onGround := r.Bool()
		if r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d EntityPositionSync decode err=%v rem=%d", c.Number, r.Err(), r.Len())
		}
		if eid != 55 || len(pos.Steps) != 1 || yRot != 90 || xRot != -12.5 || yHeadRot != 145.25 || !onGround {
			t.Fatalf("v%d EntityPositionSync mismatch: eid=%d yRot=%v xRot=%v yHeadRot=%v onGround=%v", c.Number, eid, yRot, xRot, yHeadRot, onGround)
		}
	}
}

func TestV264BundleContentsAndUpdateRecipes(t *testing.T) {
	if got := mapComponent778779(53); got != v777.ComponentBundleContents {
		t.Fatalf("mapComponent778779(53) = %d, want %d", got, v777.ComponentBundleContents)
	}
	bundle264 := v777.ItemStack{
		ItemID: 900,
		Count:  1,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{
				TypeID: 53, // minecraft:bundle_contents in 26.4/26.4.1
				Value: []v777.ItemStack{{
					ItemID: 100,
					Count:  2,
					Patch: v777.DataComponentPatch{
						Added: []v777.DataComponent{{TypeID: 54, Value: v777.PotionContents{Potion: java.Some[int32](9)}}},
					},
				}},
			}},
		},
	}
	var cw java.Writer
	cw.Int16(36)
	v777.EncodeItemStackWith(&cw, bundle264, true, mapComponent778779)
	recipes := &v777.PlayS2CUpdateRecipesPacket{
		PropertySets: []v777.RecipePropertySet{{Key: "minecraft:smoker_input", Items: []int32{5, 6}}},
		StonecutterRecipes: []v777.StonecutterRecipeDisplay{{
			Input:  v777.RecipeIngredient{Tag: "minecraft:planks"},
			Result: v777.SlotDisplay{TypeID: v777.SlotDisplayItemStack, Stack: bundle264},
		}},
	}
	for _, c := range []*Codec{V778, V779} {
		got, err := c.DecodePacket(StatePlay, v777.PlayC2SSetCreativeModeSlot, cw.B)
		if err != nil {
			t.Fatalf("v%d creative bundle decode err=%v", c.Number, err)
		}
		cs := got.(*v777.PlayC2SSetCreativeModeSlotPacket)
		if cs.SlotNum != 36 || len(cs.Item.Patch.Added) != 1 || cs.Item.Patch.Added[0].TypeID != 53 {
			t.Fatalf("v%d creative bundle mismatch: %+v", c.Number, cs)
		}
		items := cs.Item.Patch.Added[0].Value.([]v777.ItemStack)
		if len(items) != 1 || items[0].Patch.Added[0].Value.(v777.PotionContents).Potion.Val != 9 {
			t.Fatalf("v%d creative bundle nested potion mismatch: %+v", c.Number, items)
		}

		id, body, send, err := c.EncodePacket(StatePlay, recipes)
		if err != nil || !send || id != v777.PlayS2CUpdateRecipes+1 {
			t.Fatalf("v%d UpdateRecipes = (%#x, %v, %v), want %#x", c.Number, id, send, err, v777.PlayS2CUpdateRecipes+1)
		}
		r := java.NewReader(body)
		var dec v777.PlayS2CUpdateRecipesPacket
		dec.DecodeWith(r, mapComponent778779)
		if r.Err() != nil || r.Len() != 0 {
			t.Fatalf("v%d UpdateRecipes decode err=%v rem=%d", c.Number, r.Err(), r.Len())
		}
		if len(dec.StonecutterRecipes) != 1 || dec.StonecutterRecipes[0].Input.Tag != "minecraft:planks" {
			t.Fatalf("v%d UpdateRecipes mismatch: %+v", c.Number, dec)
		}
	}
}

func TestV264ChargedProjectiles(t *testing.T) {
	if got := mapComponent778779(52); got != v777.ComponentChargedProjectiles {
		t.Fatalf("mapComponent778779(52) = %d, want %d", got, v777.ComponentChargedProjectiles)
	}
	xbow264 := v777.ItemStack{
		ItemID: 1120,
		Count:  1,
		Patch: v777.DataComponentPatch{
			Added: []v777.DataComponent{{
				TypeID: 52, // minecraft:charged_projectiles in 26.4/26.4.1 (778/779)
				Value: []v777.ItemStack{{
					ItemID: 1121,
					Count:  1,
					Patch: v777.DataComponentPatch{
						Added: []v777.DataComponent{{TypeID: 54, Value: v777.PotionContents{Potion: java.Some[int32](9)}}},
					},
				}},
			}},
		},
	}
	var cw java.Writer
	cw.Int16(36)
	v777.EncodeItemStackWith(&cw, xbow264, true, mapComponent778779)
	for _, c := range []*Codec{V778, V779} {
		// Delimited creative slot decode.
		got, err := c.DecodePacket(StatePlay, v777.PlayC2SSetCreativeModeSlot, cw.B)
		if err != nil {
			t.Fatalf("v%d creative charged_projectiles decode err=%v", c.Number, err)
		}
		cs := got.(*v777.PlayC2SSetCreativeModeSlotPacket)
		if cs.SlotNum != 36 || len(cs.Item.Patch.Added) != 1 || cs.Item.Patch.Added[0].TypeID != 52 {
			t.Fatalf("v%d creative charged_projectiles mismatch: %+v", c.Number, cs)
		}
		items := cs.Item.Patch.Added[0].Value.([]v777.ItemStack)
		if len(items) != 1 || items[0].Patch.Added[0].Value.(v777.PotionContents).Potion.Val != 9 {
			t.Fatalf("v%d creative charged_projectiles nested potion mismatch: %+v", c.Number, items)
		}

		// Non-delimited ContainerSetSlot encode + decode.
		id, body, send, err := c.EncodePacket(StatePlay, &v777.PlayS2CContainerSetSlotPacket{ContainerID: 0, StateID: 1, Slot: 36, Item: xbow264})
		if err != nil || !send || id != v777.PlayS2CContainerSetSlot+1 {
			t.Fatalf("v%d slot charged_projectiles encode = (%#x, %v, %v)", c.Number, id, send, err)
		}
		r := java.NewReader(body)
		_, _, _ = r.VarInt(), r.VarInt(), r.Int16()
		dec := v777.DecodeItemStackWith(r, false, mapComponent778779)
		if r.Err() != nil || r.Len() != 0 || len(dec.Patch.Added) != 1 || dec.Patch.Added[0].TypeID != 52 {
			t.Fatalf("v%d slot charged_projectiles decode err=%v rem=%d item=%+v", c.Number, r.Err(), r.Len(), dec)
		}
		decItems := dec.Patch.Added[0].Value.([]v777.ItemStack)
		if len(decItems) != 1 || decItems[0].Patch.Added[0].Value.(v777.PotionContents).Potion.Val != 9 {
			t.Fatalf("v%d slot charged_projectiles nested potion mismatch: %+v", c.Number, decItems)
		}
	}
}
