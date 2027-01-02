package c2259

import (
	"strings"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2225"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2259"
)

func fixUpResourcePackStackPacket(in *v2225.ResourcePackStackPacket, out *v2259.ResourcePackStackPacket) {
	if in.IncludeEditorPacks {
		out.EditorPackTypes = v2259.EditorPackTypeCore
	}
}

func fixDownResourcePackStackPacket(in *v2259.ResourcePackStackPacket, out *v2225.ResourcePackStackPacket) {
	out.IncludeEditorPacks = in.EditorPackTypes != v2259.EditorPackTypeNone
}

func fixUpClientboundPlayAudioContentPacket(in *v2225.ClientboundPlayAudioContentPacket, out *v2259.ClientboundPlayAudioContentPacket) {
	switch strings.ToLower(in.PlaybackType) {
	case "sound":
		out.PlaybackType = v2259.AudioContentPlaybackTypeSound
	case "concurrentmusic":
		out.PlaybackType = v2259.AudioContentPlaybackTypeConcurrentMusic
	default:
		out.PlaybackType = v2259.AudioContentPlaybackTypeMusic
	}
}

func fixDownClientboundPlayAudioContentPacket(in *v2259.ClientboundPlayAudioContentPacket, out *v2225.ClientboundPlayAudioContentPacket) {
	switch in.PlaybackType {
	case v2259.AudioContentPlaybackTypeSound:
		out.PlaybackType = v2225.AudioContentPlaybackTypeSound
	case v2259.AudioContentPlaybackTypeConcurrentMusic:
		out.PlaybackType = "ConcurrentMusic"
	default:
		out.PlaybackType = v2225.AudioContentPlaybackTypeMusic
	}
}

func fixUpAttributeData(in *v2225.AttributeData, out *v2259.AttributeData) {
	if op := in.BoolOperation.Val; in.BoolOperation.Set && op >= 0 && op <= v2259.AttributeBoolOperationXnor {
		out.BoolOperation = op
	}
	if op := in.FloatOperation.Val; in.FloatOperation.Set && op >= 0 && op <= v2259.AttributeFloatOperationMaximum {
		out.FloatOperation = op
	}
	if op := in.ColourOperation.Val; in.ColourOperation.Set && op >= 0 && op <= v2259.AttributeColourOperationMultiply {
		out.ColourOperation = op
	}
	u := uint32(in.ColourValue)
	out.ColourValue = proto.Color{uint8(u >> 16), uint8(u >> 8), uint8(u), uint8(u >> 24)}
}

func fixDownAttributeData(in *v2259.AttributeData, out *v2225.AttributeData) {
	out.BoolOperation = proto.Some(in.BoolOperation)
	out.FloatOperation = proto.Some(in.FloatOperation)
	out.ColourOperation = proto.Some(in.ColourOperation)
	c := in.ColourValue
	out.ColourValue = int32(uint32(c[3])<<24 | uint32(c[0])<<16 | uint32(c[1])<<8 | uint32(c[2]))
}

func fixUpCameraPresetAimAssist(in *v2225.CameraPresetAimAssist, out *v2259.CameraPresetAimAssist) {
	if in.TargetMode.Set {
		out.TargetMode = proto.Some(uint8(in.TargetMode.Val))
	}
}

func fixDownCameraPresetAimAssist(in *v2259.CameraPresetAimAssist, out *v2225.CameraPresetAimAssist) {
	if in.TargetMode.Set {
		out.TargetMode = proto.Some(int32(in.TargetMode.Val))
	}
}

func fixUpDataStoreUpdate(in *v2225.DataStoreUpdate, out *v2259.DataStoreUpdate) {
	out.VariableName = in.DataStoreName
	out.UpdateCount = in.PropertyUpdateCount
	out.Value = v2259.DataStoreValue{
		ControlType: in.ControlType,
		BoolValue:   in.BoolValue,
		DoubleValue: in.DoubleValue,
		StringValue: in.StringValue,
	}
}

func fixDownDataStoreUpdate(in *v2259.DataStoreUpdate, out *v2225.DataStoreUpdate) {
	out.DataStoreName = in.VariableName
	out.PropertyUpdateCount = in.UpdateCount
	out.ControlType = in.Value.ControlType
	out.BoolValue = in.Value.BoolValue
	out.DoubleValue = in.Value.DoubleValue
	out.StringValue = in.Value.StringValue
}

func fixUpDataStoreChange(in *v2225.DataStoreChange, out *v2259.DataStoreChange) {
	out.VariableName = in.DataStoreName
	switch in.NewValue.Type {
	case v2225.DataStorePropertyTypeBool:
		out.NewValue = v2259.DataStoreValue{ControlType: v2259.DataStoreControlBoolean, BoolValue: in.NewValue.BoolValue}
	case v2225.DataStorePropertyTypeInt64:
		out.NewValue = v2259.DataStoreValue{ControlType: v2259.DataStoreControlDouble, DoubleValue: float64(in.NewValue.Int64Value)}
	case v2225.DataStorePropertyTypeDouble:
		out.NewValue = v2259.DataStoreValue{ControlType: v2259.DataStoreControlDouble, DoubleValue: in.NewValue.DoubleValue}
	case v2225.DataStorePropertyTypeString:
		out.NewValue = v2259.DataStoreValue{ControlType: v2259.DataStoreControlString, StringValue: in.NewValue.StringValue}
	default:
		out.NewValue = v2259.DataStoreValue{ControlType: v2259.DataStoreControlDouble}
	}
}

func fixDownDataStoreChange(in *v2259.DataStoreChange, out *v2225.DataStoreChange) {
	out.DataStoreName = in.VariableName
	switch in.NewValue.ControlType {
	case v2259.DataStoreControlBoolean:
		out.NewValue = v2225.DataStorePropertyValue{Type: v2225.DataStorePropertyTypeBool, BoolValue: in.NewValue.BoolValue}
	case v2259.DataStoreControlDouble:
		out.NewValue = v2225.DataStorePropertyValue{Type: v2225.DataStorePropertyTypeDouble, DoubleValue: in.NewValue.DoubleValue}
	case v2259.DataStoreControlString:
		out.NewValue = v2225.DataStorePropertyValue{Type: v2225.DataStorePropertyTypeString, StringValue: in.NewValue.StringValue}
	}
}

func fixUpDataStoreRemoval(in *v2225.DataStoreRemoval, out *v2259.DataStoreRemoval) {
	out.VariableName = in.DataStoreName
}

func fixDownDataStoreRemoval(in *v2259.DataStoreRemoval, out *v2225.DataStoreRemoval) {
	out.DataStoreName = in.VariableName
}

// fixDownClientMovementPredictionSyncPacket clones ActorFlags and truncates it
// to the 131-bit width expected by v2225..v2168 so bits 131..132 of v2259 do
// not panic writeBitset during down-conversion.
func fixDownClientMovementPredictionSyncPacket(in *v2259.ClientMovementPredictionSyncPacket, out *v2225.ClientMovementPredictionSyncPacket) {
	if len(in.ActorFlags) == 0 {
		out.ActorFlags = nil
		return
	}
	n := min(len(in.ActorFlags), 3)
	b := make(v2225.Bitset, n)
	copy(b, in.ActorFlags[:n])
	if len(b) == 3 {
		b[2] &= (1 << (131 - 128)) - 1
	}
	out.ActorFlags = b
}

// downValues returns false for a packet of 2259 that holds a value of an
// enum 2225 has not, which it leaves out.
func downValues(pk proto.Packet) bool {
	if e, ok := pk.(*v2259.LevelSoundEventPacket); ok {
		return e.SoundType != v2259.SoundEventRecordFlurry
	}
	return true
}
