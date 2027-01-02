package c2259

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2225"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2259"
)

func one(t *testing.T, f func(proto.Packet) []proto.Packet, c codec, pk proto.Packet) proto.Packet {
	t.Helper()
	pks := f(pk)
	if len(pks) != 1 {
		t.Fatalf("%T converts to %d packets", pk, len(pks))
	}
	b, ok := encode(pks[0])
	if !ok {
		t.Fatalf("%T converts to %+v, which does not encode", pk, pks[0])
	}
	back, ok := decode(c, pks[0].ID(), b)
	if !ok {
		t.Fatalf("%T converts to bytes % x that do not decode with %s", pk, head(b), c.name)
	}
	return back
}

func roundTrip(t *testing.T, pk proto.Packet) proto.Packet {
	t.Helper()
	up := one(t, Up, to, pk)
	down := one(t, Down, from, up)
	want, _ := encode(pk)
	if got, _ := encode(down); !bytes.Equal(got, want) {
		t.Fatalf("%T comes back as %+v, not %+v", pk, down, pk)
	}
	return up
}

func TestResourcePackStackAndAudio(t *testing.T) {
	upStack := roundTrip(t, &v2225.ResourcePackStackPacket{IncludeEditorPacks: true, BaseGameVersion: "1.26.60"}).(*v2259.ResourcePackStackPacket)
	if upStack.EditorPackTypes != v2259.EditorPackTypeCore {
		t.Fatalf("EditorPackTypes %d, want Core", upStack.EditorPackTypes)
	}
	roundTrip(t, &v2225.ResourcePackStackPacket{IncludeEditorPacks: false})

	upAudio := roundTrip(t, &v2225.ClientboundPlayAudioContentPacket{PlaybackType: v2225.AudioContentPlaybackTypeSound}).(*v2259.ClientboundPlayAudioContentPacket)
	if upAudio.PlaybackType != v2259.AudioContentPlaybackTypeSound {
		t.Fatalf("PlaybackType %d, want Sound", upAudio.PlaybackType)
	}
	downConcurrent := one(t, Down, from, &v2259.ClientboundPlayAudioContentPacket{PlaybackType: v2259.AudioContentPlaybackTypeConcurrentMusic}).(*v2225.ClientboundPlayAudioContentPacket)
	if downConcurrent.PlaybackType != "ConcurrentMusic" {
		t.Fatalf("PlaybackType down %q", downConcurrent.PlaybackType)
	}

	flurry := &v2259.LevelSoundEventPacket{SoundType: v2259.SoundEventRecordFlurry}
	if got := Down(flurry); len(got) != 0 || DownKeeps(flurry) {
		t.Fatalf("record.flurry down=%v keeps=%v, want dropped", got, DownKeeps(flurry))
	}
	bounce := &v2259.LevelSoundEventPacket{SoundType: v2259.SoundEventRecordBounce}
	if got := Down(bounce); len(got) != 1 || got[0] != bounce || !DownKeeps(bounce) {
		t.Fatalf("record.bounce down=%v keeps=%v, want kept", got, DownKeeps(bounce))
	}
}

func TestSkinTextDisconnectAndStackActions(t *testing.T) {
	roundTrip(t, &v2225.DisconnectPacket{Reason: 1, Message: "bye", FilteredMessage: "bye"})
	roundTrip(t, &v2225.DisconnectPacket{HideDisconnectionScreen: true})

	upText := roundTrip(t, &v2225.TextPacket{TextType: v2225.TextTypeJukeboxPopup, Message: "msg", Parameters: []string{"a"}}).(*v2259.TextPacket)
	if upText.Queue || upText.Message != "msg" {
		t.Fatalf("text %+v", upText)
	}

	upSkin := roundTrip(t, &v2225.PlayerSkinPacket{Skin: v2225.Skin{SkinID: "s", Trusted: true}}).(*v2259.PlayerSkinPacket)
	if upSkin.Skin.Trusted != proto.Some(true) {
		t.Fatalf("skin trusted %+v", upSkin.Skin.Trusted)
	}
	unsetSkin := one(t, Down, from, &v2259.PlayerSkinPacket{Skin: v2259.Skin{SkinID: "s"}}).(*v2225.PlayerSkinPacket)
	if unsetSkin.Skin.Trusted {
		t.Fatalf("unset skin trusted back true")
	}

	req := &v2225.ItemStackRequestPacket{Requests: []v2225.ItemStackRequest{{Actions: []v2225.StackRequestAction{
		&v2225.CraftReservedStackRequestAction{ReservedID: "disc.track"},
	}}}}
	upReq := roundTrip(t, req).(*v2259.ItemStackRequestPacket)
	if a, ok := upReq.Requests[0].Actions[0].(*v2259.CraftDiscPressStackRequestAction); !ok || a.TrackSoundEventID != "disc.track" {
		t.Fatalf("disc press action %+v", upReq.Requests[0].Actions[0])
	}
}

func TestAttributesAimAssistAndDataStore(t *testing.T) {
	attr := &v2225.ClientBoundAttributeLayerSyncPacket{
		Layers: []v2225.AttributeLayerData{{
			Name: "l",
			EnvironmentAttributes: []v2225.EnvironmentAttributeData{
				{
					AttributeName: "sky",
					Attribute:     v2225.AttributeData{Type: 2, ColourValue: -0x00eeddcd, ColourOperation: proto.Some(int32(1))},
				},
			},
		}},
	}
	upAttr := roundTrip(t, attr).(*v2259.ClientBoundAttributeLayerSyncPacket)
	got := upAttr.Layers[0].EnvironmentAttributes[0].Attribute
	if got.ColourValue != (proto.Color{0x11, 0x22, 0x33, 0xff}) || got.ColourOperation != 1 {
		t.Fatalf("attribute %+v", got)
	}

	roundTrip(t, &v2225.CameraPresetsPacket{Presets: []v2225.CameraPreset{{
		Name:      "p",
		AimAssist: proto.Some(v2225.CameraPresetAimAssist{TargetMode: proto.Some(int32(2))}),
	}}})

	roundTrip(t, &v2225.ServerBoundDataStorePacket{
		Update: v2225.DataStoreUpdate{DataStoreName: "v", ControlType: v2225.DataStoreControlString, StringValue: "hi", PropertyUpdateCount: 3},
	})
	roundTrip(t, &v2225.ClientBoundDataStorePacket{
		Updates: []v2225.DataStoreChangeEntry{{
			ChangeType: 0,
			Change:     v2225.DataStoreChange{DataStoreName: "v", UpdateCount: 4, NewValue: v2225.DataStorePropertyValue{Type: v2225.DataStorePropertyTypeBool, BoolValue: true}},
		}},
	})
}

func TestDownClientMovementPredictionSyncBitset(t *testing.T) {
	var flags v2259.Bitset
	flags.Set(0)
	flags.Set(130)
	flags.Set(131)
	flags.Set(132)
	in := &v2259.ClientMovementPredictionSyncPacket{
		ActorFlags:     flags,
		EntityUniqueID: 42,
		Flying:         true,
	}
	down := one(t, Down, from, in).(*v2225.ClientMovementPredictionSyncPacket)
	if !down.ActorFlags.Has(0) || !down.ActorFlags.Has(130) {
		t.Fatalf("down ActorFlags lost lower bits: %x", down.ActorFlags)
	}
	if down.ActorFlags.Has(131) || down.ActorFlags.Has(132) {
		t.Fatalf("down ActorFlags retained bits >= 131: %x", down.ActorFlags)
	}
	// Original packet bitset must not be mutated in place.
	if !in.ActorFlags.Has(131) || !in.ActorFlags.Has(132) {
		t.Fatalf("input ActorFlags mutated: %x", in.ActorFlags)
	}
	// Even a malformed 4-word bitset must truncate cleanly without panicking.
	inExtra := &v2259.ClientMovementPredictionSyncPacket{
		ActorFlags: v2259.Bitset{1, 0, ^uint64(0), ^uint64(0)},
	}
	downExtra := one(t, Down, from, inExtra).(*v2225.ClientMovementPredictionSyncPacket)
	if !downExtra.ActorFlags.Has(0) || !downExtra.ActorFlags.Has(130) || downExtra.ActorFlags.Has(131) {
		t.Fatalf("extra-word down ActorFlags = %x", downExtra.ActorFlags)
	}
}

func TestTypedNilUnionNoPanic(t *testing.T) {
	if got := downItemDescriptor((*v2259.DefaultItemDescriptor)(nil)); got != nil {
		t.Fatalf("downItemDescriptor(typed-nil) = %v, want nil", got)
	}
	if got := upItemDescriptor((*v2225.DefaultItemDescriptor)(nil)); got != nil {
		t.Fatalf("upItemDescriptor(typed-nil) = %v, want nil", got)
	}
	if got := downStackRequestAction(nil); got != nil {
		t.Fatalf("downStackRequestAction(nil) = %v, want nil", got)
	}
	var a v2259.StackRequestAction = (*v2259.CraftDiscPressStackRequestAction)(nil)
	if got := downStackRequestAction(&a); got != nil {
		t.Fatalf("downStackRequestAction(typed-nil) = %v, want nil", got)
	}
}

func TestCoverage(t *testing.T) {
	for _, id := range changed {
		if reviewed[id] == "" {
			t.Errorf("packet %d changed and is not reviewed in coverage.go", id)
		}
		if _, ok := upPacket(from.new(id)); !ok {
			t.Errorf("packet %d has no converter up", id)
		}
		if _, ok := downPacket(to.new(id)); !ok {
			t.Errorf("packet %d has no converter down", id)
		}
	}
	for id := range reviewed {
		if !slices.Contains(changed, id) {
			t.Errorf("packet %d is reviewed and did not change", id)
		}
	}
	for _, id := range added {
		if noForm[id] == "" {
			t.Errorf("packet %d of 2259 has no form in 2225 and is not listed", id)
		}
		if pks := Down(to.new(id)); len(pks) != 0 {
			t.Errorf("packet %d of 2259 goes down", id)
		}
	}
	for _, id := range removed {
		if noForm[id] == "" || len(Up(from.new(id))) != 0 {
			t.Errorf("packet %d of 2225 has no form in 2259 and is not left out", id)
		}
	}
}

func FuzzUpDown(f *testing.F) {
	rng := rand.New(rand.NewPCG(5, 6))
	for _, id := range changed {
		for _, b := range samples(rng, id)[:2] {
			f.Add(uint16(id), b)
		}
	}
	f.Fuzz(func(t *testing.T, id uint16, b []byte) {
		for _, c := range []struct {
			src, dst codec
			step     func(proto.Packet) []proto.Packet
		}{{from, to, Up}, {to, from, Down}} {
			pk, ok := decode(c.src, uint32(id)&0x3ff, b)
			if !ok {
				continue
			}
			for _, out := range c.step(pk) {
				if _, ok := encode(out); !ok {
					t.Fatalf("packet %d of %s converts to %+v, which does not encode", id, c.src.name, out)
				}
			}
		}
	})
}
