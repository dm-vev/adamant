package v777

import (
	"fmt"

	"github.com/dm-vev/adamant/net/java"
)

// PlayC2SAcceptTeleportationPacket is Play C2S 0x00 (26.3 includes claimed position/rotation).
type PlayC2SAcceptTeleportationPacket struct {
	IDField int32
	PosRot  PositionAndRotation
}

func (p *PlayC2SAcceptTeleportationPacket) ID() int32 { return PlayC2SAcceptTeleportation }
func (p *PlayC2SAcceptTeleportationPacket) Encode(w *java.Writer) {
	w.VarInt(p.IDField)
	p.PosRot.encode(w)
}
func (p *PlayC2SAcceptTeleportationPacket) Decode(r *java.Reader) {
	p.IDField = r.VarInt()
	p.PosRot = decodePositionAndRotation(r)
}

// PlayC2SAttackPacket is Play C2S 0x01 (replaces Swing-attack interact subaction in 26.3).
type PlayC2SAttackPacket struct{ EntityID int32 }

func (p *PlayC2SAttackPacket) ID() int32             { return PlayC2SAttack }
func (p *PlayC2SAttackPacket) Encode(w *java.Writer) { w.VarInt(p.EntityID) }
func (p *PlayC2SAttackPacket) Decode(r *java.Reader) { p.EntityID = r.VarInt() }

// PlayC2SBlockEntityTagQueryPacket is Play C2S 0x02.
type PlayC2SBlockEntityTagQueryPacket struct {
	TransactionID int32
	Pos           java.Position
}

func (p *PlayC2SBlockEntityTagQueryPacket) ID() int32 { return PlayC2SBlockEntityTagQuery }
func (p *PlayC2SBlockEntityTagQueryPacket) Encode(w *java.Writer) {
	w.VarInt(p.TransactionID)
	w.Position(p.Pos)
}
func (p *PlayC2SBlockEntityTagQueryPacket) Decode(r *java.Reader) {
	p.TransactionID = r.VarInt()
	p.Pos = r.Position()
}

// PlayC2SBundleItemSelectedPacket is Play C2S 0x03 (ServerboundSelectBundleItemPacket).
type PlayC2SBundleItemSelectedPacket struct {
	SlotIndex         int32
	SelectedItemIndex int32
}

func (p *PlayC2SBundleItemSelectedPacket) ID() int32 { return PlayC2SBundleItemSelected }
func (p *PlayC2SBundleItemSelectedPacket) Encode(w *java.Writer) {
	w.VarInt(p.SlotIndex)
	w.VarInt(p.SelectedItemIndex)
}
func (p *PlayC2SBundleItemSelectedPacket) Decode(r *java.Reader) {
	p.SlotIndex = r.VarInt()
	p.SelectedItemIndex = r.VarInt()
	if p.SelectedItemIndex < 0 && p.SelectedItemIndex != -1 {
		r.Failf("v777: invalid bundle selectedItemIndex %d", p.SelectedItemIndex)
	}
}

// PlayC2SChangeDifficultyPacket is Play C2S 0x04.
type PlayC2SChangeDifficultyPacket struct{ Difficulty uint8 }

func (p *PlayC2SChangeDifficultyPacket) ID() int32             { return PlayC2SChangeDifficulty }
func (p *PlayC2SChangeDifficultyPacket) Encode(w *java.Writer) { w.VarInt(int32(p.Difficulty)) }
func (p *PlayC2SChangeDifficultyPacket) Decode(r *java.Reader) {
	d := r.VarInt()
	if d < 0 || d > 3 {
		r.Failf("v777: invalid difficulty %d", d)
		return
	}
	p.Difficulty = uint8(d)
}

// PlayC2SChangeGameModePacket is Play C2S 0x05.
type PlayC2SChangeGameModePacket struct{ Mode int32 }

func (p *PlayC2SChangeGameModePacket) ID() int32             { return PlayC2SChangeGameMode }
func (p *PlayC2SChangeGameModePacket) Encode(w *java.Writer) { w.VarInt(p.Mode) }
func (p *PlayC2SChangeGameModePacket) Decode(r *java.Reader) { p.Mode = r.VarInt() }

// PlayC2SChatAckPacket is Play C2S 0x06.
type PlayC2SChatAckPacket struct{ Offset int32 }

func (p *PlayC2SChatAckPacket) ID() int32             { return PlayC2SChatAck }
func (p *PlayC2SChatAckPacket) Encode(w *java.Writer) { w.VarInt(p.Offset) }
func (p *PlayC2SChatAckPacket) Decode(r *java.Reader) { p.Offset = r.VarInt() }

// PlayC2SChatCommandPacket is Play C2S 0x07.
type PlayC2SChatCommandPacket struct{ Command string }

func (p *PlayC2SChatCommandPacket) ID() int32             { return PlayC2SChatCommand }
func (p *PlayC2SChatCommandPacket) Encode(w *java.Writer) { w.String(p.Command) }
func (p *PlayC2SChatCommandPacket) Decode(r *java.Reader) { p.Command = r.String() }

// LastSeenUpdate encodes LastSeenMessages.Update (offset + 20-bit FixedBitSet + checksum).
type LastSeenUpdate struct {
	Offset       int32
	Acknowledged []byte // 3 bytes for FixedBitSet(20)
	Checksum     int8
}

func (l LastSeenUpdate) encode(w *java.Writer) {
	w.VarInt(l.Offset)
	w.FixedBitSet(20, l.Acknowledged)
	w.Int8(l.Checksum)
}

func decodeLastSeenUpdate(r *java.Reader) LastSeenUpdate {
	return LastSeenUpdate{
		Offset:       r.VarInt(),
		Acknowledged: r.FixedBitSet(20),
		Checksum:     r.Int8(),
	}
}

// ArgumentSignature is a named 256-byte chat command argument signature.
type ArgumentSignature struct {
	Name      string
	Signature []byte
}

// PlayC2SChatCommandSignedPacket is Play C2S 0x08.
type PlayC2SChatCommandSignedPacket struct {
	Command            string
	Timestamp          int64
	Salt               int64
	ArgumentSignatures []ArgumentSignature
	LastSeen           LastSeenUpdate
}

func (p *PlayC2SChatCommandSignedPacket) ID() int32 { return PlayC2SChatCommandSigned }
func (p *PlayC2SChatCommandSignedPacket) Encode(w *java.Writer) {
	w.String(p.Command)
	w.Int64(p.Timestamp)
	w.Int64(p.Salt)
	java.WriteSlice(w, p.ArgumentSignatures, func(w *java.Writer, a ArgumentSignature) {
		w.String(a.Name)
		if len(a.Signature) != 256 {
			w.Fail(fmt.Errorf("v777: argument signature length %d != 256", len(a.Signature)))
			return
		}
		w.Bytes(a.Signature)
	})
	p.LastSeen.encode(w)
}
func (p *PlayC2SChatCommandSignedPacket) Decode(r *java.Reader) {
	p.Command = r.String()
	p.Timestamp = r.Int64()
	p.Salt = r.Int64()
	p.ArgumentSignatures = java.ReadSlice(r, 8, func(r *java.Reader) ArgumentSignature {
		return ArgumentSignature{Name: r.StringMax(16), Signature: r.Next(256)}
	})
	p.LastSeen = decodeLastSeenUpdate(r)
}

// PlayC2SChatPacket is Play C2S 0x09.
type PlayC2SChatPacket struct {
	Message   string
	Timestamp int64
	Salt      int64
	Signature java.Optional[[]byte]
	LastSeen  LastSeenUpdate
}

func (p *PlayC2SChatPacket) ID() int32 { return PlayC2SChat }
func (p *PlayC2SChatPacket) Encode(w *java.Writer) {
	w.String(p.Message)
	w.Int64(p.Timestamp)
	w.Int64(p.Salt)
	java.WriteOptional(w, p.Signature, func(w *java.Writer, sig []byte) {
		if len(sig) != 256 {
			w.Fail(fmt.Errorf("v777: chat signature length %d != 256", len(sig)))
			return
		}
		w.Bytes(sig)
	})
	p.LastSeen.encode(w)
}
func (p *PlayC2SChatPacket) Decode(r *java.Reader) {
	p.Message = r.StringMax(256)
	p.Timestamp = r.Int64()
	p.Salt = r.Int64()
	p.Signature = java.ReadOptional(r, func(r *java.Reader) []byte { return r.Next(256) })
	p.LastSeen = decodeLastSeenUpdate(r)
}

// PlayC2SChatSessionUpdatePacket is Play C2S 0x0A.
type PlayC2SChatSessionUpdatePacket struct{ ChatSession RemoteChatSessionData }

func (p *PlayC2SChatSessionUpdatePacket) ID() int32             { return PlayC2SChatSessionUpdate }
func (p *PlayC2SChatSessionUpdatePacket) Encode(w *java.Writer) { p.ChatSession.encode(w) }
func (p *PlayC2SChatSessionUpdatePacket) Decode(r *java.Reader) {
	p.ChatSession = decodeRemoteChatSessionData(r)
}

// PlayC2SChunkBatchReceivedPacket is Play C2S 0x0B.
type PlayC2SChunkBatchReceivedPacket struct{ DesiredChunksPerTick float32 }

func (p *PlayC2SChunkBatchReceivedPacket) ID() int32             { return PlayC2SChunkBatchReceived }
func (p *PlayC2SChunkBatchReceivedPacket) Encode(w *java.Writer) { w.Float32(p.DesiredChunksPerTick) }
func (p *PlayC2SChunkBatchReceivedPacket) Decode(r *java.Reader) {
	p.DesiredChunksPerTick = r.Float32()
}

// PlayC2SClientCommandPacket is Play C2S 0x0C.
type PlayC2SClientCommandPacket struct{ Action int32 }

func (p *PlayC2SClientCommandPacket) ID() int32             { return PlayC2SClientCommand }
func (p *PlayC2SClientCommandPacket) Encode(w *java.Writer) { w.VarInt(p.Action) }
func (p *PlayC2SClientCommandPacket) Decode(r *java.Reader) { p.Action = r.VarInt() }

// PlayC2SClientTickEndPacket is Play C2S 0x0D.
type PlayC2SClientTickEndPacket struct{}

func (p *PlayC2SClientTickEndPacket) ID() int32           { return PlayC2SClientTickEnd }
func (p *PlayC2SClientTickEndPacket) Encode(*java.Writer) {}
func (p *PlayC2SClientTickEndPacket) Decode(*java.Reader) {}

// PlayC2SClientInformationPacket is Play C2S 0x0E (identical wire fields to Config C2S 0x00).
type PlayC2SClientInformationPacket struct{ ConfigClientInformationPacket }

func (p *PlayC2SClientInformationPacket) ID() int32             { return PlayC2SClientInformation }
func (p *PlayC2SClientInformationPacket) Encode(w *java.Writer) { p.encodeFields(w) }
func (p *PlayC2SClientInformationPacket) Decode(r *java.Reader) { p.decodeFields(r) }

// PlayC2SCommandSuggestionPacket is Play C2S 0x0F.
type PlayC2SCommandSuggestionPacket struct {
	TransactionID int32
	Command       string
}

func (p *PlayC2SCommandSuggestionPacket) ID() int32 { return PlayC2SCommandSuggestion }
func (p *PlayC2SCommandSuggestionPacket) Encode(w *java.Writer) {
	w.VarInt(p.TransactionID)
	w.String(p.Command)
}
func (p *PlayC2SCommandSuggestionPacket) Decode(r *java.Reader) {
	p.TransactionID = r.VarInt()
	p.Command = r.StringMax(32500)
}

// PlayC2SConfigurationAcknowledgedPacket is Play C2S 0x10.
type PlayC2SConfigurationAcknowledgedPacket struct{}

func (p *PlayC2SConfigurationAcknowledgedPacket) ID() int32           { return PlayC2SConfigurationAcknowledged }
func (p *PlayC2SConfigurationAcknowledgedPacket) Encode(*java.Writer) {}
func (p *PlayC2SConfigurationAcknowledgedPacket) Decode(*java.Reader) {}

// PlayC2SContainerButtonClickPacket is Play C2S 0x11.
type PlayC2SContainerButtonClickPacket struct {
	ContainerID int32
	ButtonID    int32
}

func (p *PlayC2SContainerButtonClickPacket) ID() int32 { return PlayC2SContainerButtonClick }
func (p *PlayC2SContainerButtonClickPacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	w.VarInt(p.ButtonID)
}
func (p *PlayC2SContainerButtonClickPacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.ButtonID = r.VarInt()
}

// ChangedSlotHash pairs a slot index with its HashedStack in PlayC2SContainerClick (0x12).
type ChangedSlotHash struct {
	Slot int16
	Item HashedStack
}

// PlayC2SContainerClickPacket is Play C2S 0x12 (uses 26.3 HashedStack).
type PlayC2SContainerClickPacket struct {
	ContainerID  int32
	StateID      int32
	SlotNum      int16
	ButtonNum    int8
	ContainerIn  int32
	ChangedSlots []ChangedSlotHash
	CarriedItem  HashedStack
}

func (p *PlayC2SContainerClickPacket) ID() int32 { return PlayC2SContainerClick }
func (p *PlayC2SContainerClickPacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	w.VarInt(p.StateID)
	w.Int16(p.SlotNum)
	w.Int8(p.ButtonNum)
	w.VarInt(p.ContainerIn)
	java.WriteSlice(w, p.ChangedSlots, func(w *java.Writer, cs ChangedSlotHash) {
		w.Int16(cs.Slot)
		cs.Item.encode(w)
	})
	p.CarriedItem.encode(w)
}
func (p *PlayC2SContainerClickPacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.StateID = r.VarInt()
	p.SlotNum = r.Int16()
	p.ButtonNum = r.Int8()
	p.ContainerIn = r.VarInt()
	p.ChangedSlots = java.ReadSlice(r, 128, func(r *java.Reader) ChangedSlotHash {
		return ChangedSlotHash{Slot: r.Int16(), Item: decodeHashedStack(r)}
	})
	p.CarriedItem = decodeHashedStack(r)
}

// PlayC2SContainerClosePacket is Play C2S 0x13.
type PlayC2SContainerClosePacket struct{ ContainerID int32 }

func (p *PlayC2SContainerClosePacket) ID() int32             { return PlayC2SContainerClose }
func (p *PlayC2SContainerClosePacket) Encode(w *java.Writer) { w.VarInt(p.ContainerID) }
func (p *PlayC2SContainerClosePacket) Decode(r *java.Reader) { p.ContainerID = r.VarInt() }

// PlayC2SContainerSlotStateChangedPacket is Play C2S 0x14.
type PlayC2SContainerSlotStateChangedPacket struct {
	SlotID      int32
	ContainerID int32
	NewState    bool
}

func (p *PlayC2SContainerSlotStateChangedPacket) ID() int32 { return PlayC2SContainerSlotStateChanged }
func (p *PlayC2SContainerSlotStateChangedPacket) Encode(w *java.Writer) {
	w.VarInt(p.SlotID)
	w.VarInt(p.ContainerID)
	w.Bool(p.NewState)
}
func (p *PlayC2SContainerSlotStateChangedPacket) Decode(r *java.Reader) {
	p.SlotID = r.VarInt()
	p.ContainerID = r.VarInt()
	p.NewState = r.Bool()
}

// PlayC2SCookieResponsePacket is Play C2S 0x15.
type PlayC2SCookieResponsePacket struct {
	Key     string
	Payload java.Optional[[]byte]
}

func (p *PlayC2SCookieResponsePacket) ID() int32 { return PlayC2SCookieResponse }
func (p *PlayC2SCookieResponsePacket) Encode(w *java.Writer) {
	w.String(p.Key)
	java.WriteOptional(w, p.Payload, (*java.Writer).ByteArray)
}
func (p *PlayC2SCookieResponsePacket) Decode(r *java.Reader) {
	p.Key = r.String()
	p.Payload = java.ReadOptional(r, func(r *java.Reader) []byte { return r.ByteArrayMax(5120) })
}

// PlayC2SCustomPayloadPacket is Play C2S 0x16.
type PlayC2SCustomPayloadPacket struct {
	Channel string
	Data    []byte
}

func (p *PlayC2SCustomPayloadPacket) ID() int32 { return PlayC2SCustomPayload }
func (p *PlayC2SCustomPayloadPacket) Encode(w *java.Writer) {
	w.String(p.Channel)
	w.Bytes(p.Data)
}
func (p *PlayC2SCustomPayloadPacket) Decode(r *java.Reader) {
	p.Channel = r.String()
	if r.Len() > 32767 {
		r.Failf("v777: custom payload length %d exceeds 32767", r.Len())
		return
	}
	p.Data = r.Bytes()
}

// PlayC2SEditBookPacket is Play C2S 0x18.
type PlayC2SEditBookPacket struct {
	Slot  int32
	Pages []string
	Title java.Optional[string]
}

func (p *PlayC2SEditBookPacket) ID() int32 { return PlayC2SEditBook }
func (p *PlayC2SEditBookPacket) Encode(w *java.Writer) {
	w.VarInt(p.Slot)
	java.WriteSlice(w, p.Pages, (*java.Writer).String)
	java.WriteOptional(w, p.Title, (*java.Writer).String)
}
func (p *PlayC2SEditBookPacket) Decode(r *java.Reader) {
	p.Slot = r.VarInt()
	p.Pages = java.ReadSlice(r, 100, func(r *java.Reader) string { return r.StringMax(1024) })
	p.Title = java.ReadOptional(r, func(r *java.Reader) string { return r.StringMax(32) })
}

// PlayC2SEntityTagQueryPacket is Play C2S 0x19.
type PlayC2SEntityTagQueryPacket struct {
	TransactionID int32
	EntityID      int32
}

func (p *PlayC2SEntityTagQueryPacket) ID() int32 { return PlayC2SEntityTagQuery }
func (p *PlayC2SEntityTagQueryPacket) Encode(w *java.Writer) {
	w.VarInt(p.TransactionID)
	w.VarInt(p.EntityID)
}
func (p *PlayC2SEntityTagQueryPacket) Decode(r *java.Reader) {
	p.TransactionID = r.VarInt()
	p.EntityID = r.VarInt()
}

// PlayC2SInteractPacket is Play C2S 0x1A (26.3 flat layout with LpVec3 location).
type PlayC2SInteractPacket struct {
	EntityID             int32
	Hand                 int32
	Location             Vec3
	UsingSecondaryAction bool
}

func (p *PlayC2SInteractPacket) ID() int32 { return PlayC2SInteract }
func (p *PlayC2SInteractPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.VarInt(p.Hand)
	EncodeLpVec3(w, p.Location)
	w.Bool(p.UsingSecondaryAction)
}
func (p *PlayC2SInteractPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Hand = r.VarInt()
	p.Location = DecodeLpVec3(r)
	p.UsingSecondaryAction = r.Bool()
}

// PlayC2SKeepAlivePacket is Play C2S 0x1C.
type PlayC2SKeepAlivePacket struct{ KeepAliveID int64 }

func (p *PlayC2SKeepAlivePacket) ID() int32             { return PlayC2SKeepAlive }
func (p *PlayC2SKeepAlivePacket) Encode(w *java.Writer) { w.Int64(p.KeepAliveID) }
func (p *PlayC2SKeepAlivePacket) Decode(r *java.Reader) { p.KeepAliveID = r.Int64() }

// PlayC2SLockDifficultyPacket is Play C2S 0x1D.
type PlayC2SLockDifficultyPacket struct{ Locked bool }

func (p *PlayC2SLockDifficultyPacket) ID() int32             { return PlayC2SLockDifficulty }
func (p *PlayC2SLockDifficultyPacket) Encode(w *java.Writer) { w.Bool(p.Locked) }
func (p *PlayC2SLockDifficultyPacket) Decode(r *java.Reader) { p.Locked = r.Bool() }

// Player move flag bits for MovePlayer* packets (0x1E..0x21).
const (
	MoveFlagOnGround            uint8 = 1 << 0
	MoveFlagHorizontalCollision uint8 = 1 << 1
)

// PlayC2SMovePlayerPosPacket is Play C2S 0x1E.
type PlayC2SMovePlayerPosPacket struct {
	X, Y, Z float64
	Flags   uint8
}

func (p *PlayC2SMovePlayerPosPacket) ID() int32 { return PlayC2SMovePlayerPos }
func (p *PlayC2SMovePlayerPosPacket) Encode(w *java.Writer) {
	w.Float64(p.X)
	w.Float64(p.Y)
	w.Float64(p.Z)
	w.Byte(p.Flags)
}
func (p *PlayC2SMovePlayerPosPacket) Decode(r *java.Reader) {
	p.X, p.Y, p.Z = r.Float64(), r.Float64(), r.Float64()
	p.Flags = r.Byte()
}

// PlayC2SMovePlayerPosRotPacket is Play C2S 0x1F.
type PlayC2SMovePlayerPosRotPacket struct {
	X, Y, Z float64
	YRot    float32
	XRot    float32
	Flags   uint8
}

func (p *PlayC2SMovePlayerPosRotPacket) ID() int32 { return PlayC2SMovePlayerPosRot }
func (p *PlayC2SMovePlayerPosRotPacket) Encode(w *java.Writer) {
	w.Float64(p.X)
	w.Float64(p.Y)
	w.Float64(p.Z)
	w.Float32(p.YRot)
	w.Float32(p.XRot)
	w.Byte(p.Flags)
}
func (p *PlayC2SMovePlayerPosRotPacket) Decode(r *java.Reader) {
	p.X, p.Y, p.Z = r.Float64(), r.Float64(), r.Float64()
	p.YRot, p.XRot = r.Float32(), r.Float32()
	p.Flags = r.Byte()
}

// PlayC2SMovePlayerRotPacket is Play C2S 0x20.
type PlayC2SMovePlayerRotPacket struct {
	YRot  float32
	XRot  float32
	Flags uint8
}

func (p *PlayC2SMovePlayerRotPacket) ID() int32 { return PlayC2SMovePlayerRot }
func (p *PlayC2SMovePlayerRotPacket) Encode(w *java.Writer) {
	w.Float32(p.YRot)
	w.Float32(p.XRot)
	w.Byte(p.Flags)
}
func (p *PlayC2SMovePlayerRotPacket) Decode(r *java.Reader) {
	p.YRot, p.XRot = r.Float32(), r.Float32()
	p.Flags = r.Byte()
}

// PlayC2SMovePlayerStatusOnlyPacket is Play C2S 0x21.
type PlayC2SMovePlayerStatusOnlyPacket struct{ Flags uint8 }

func (p *PlayC2SMovePlayerStatusOnlyPacket) ID() int32             { return PlayC2SMovePlayerStatusOnly }
func (p *PlayC2SMovePlayerStatusOnlyPacket) Encode(w *java.Writer) { w.Byte(p.Flags) }
func (p *PlayC2SMovePlayerStatusOnlyPacket) Decode(r *java.Reader) { p.Flags = r.Byte() }

// PlayC2SMoveVehiclePacket is Play C2S 0x22.
type PlayC2SMoveVehiclePacket struct {
	PosRot   PositionAndRotation
	OnGround bool
}

func (p *PlayC2SMoveVehiclePacket) ID() int32 { return PlayC2SMoveVehicle }
func (p *PlayC2SMoveVehiclePacket) Encode(w *java.Writer) {
	p.PosRot.encode(w)
	w.Bool(p.OnGround)
}
func (p *PlayC2SMoveVehiclePacket) Decode(r *java.Reader) {
	p.PosRot = decodePositionAndRotation(r)
	p.OnGround = r.Bool()
}

// PlayC2SPaddleBoatPacket is Play C2S 0x23.
type PlayC2SPaddleBoatPacket struct {
	Left  bool
	Right bool
}

func (p *PlayC2SPaddleBoatPacket) ID() int32 { return PlayC2SPaddleBoat }
func (p *PlayC2SPaddleBoatPacket) Encode(w *java.Writer) {
	w.Bool(p.Left)
	w.Bool(p.Right)
}
func (p *PlayC2SPaddleBoatPacket) Decode(r *java.Reader) {
	p.Left = r.Bool()
	p.Right = r.Bool()
}

// PlayC2SPickItemFromBlockPacket is Play C2S 0x24.
type PlayC2SPickItemFromBlockPacket struct {
	Pos         java.Position
	IncludeData bool
}

func (p *PlayC2SPickItemFromBlockPacket) ID() int32 { return PlayC2SPickItemFromBlock }
func (p *PlayC2SPickItemFromBlockPacket) Encode(w *java.Writer) {
	w.Position(p.Pos)
	w.Bool(p.IncludeData)
}
func (p *PlayC2SPickItemFromBlockPacket) Decode(r *java.Reader) {
	p.Pos = r.Position()
	p.IncludeData = r.Bool()
}

// PlayC2SPickItemFromEntityPacket is Play C2S 0x25.
type PlayC2SPickItemFromEntityPacket struct {
	EntityID    int32
	IncludeData bool
}

func (p *PlayC2SPickItemFromEntityPacket) ID() int32 { return PlayC2SPickItemFromEntity }
func (p *PlayC2SPickItemFromEntityPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.Bool(p.IncludeData)
}
func (p *PlayC2SPickItemFromEntityPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.IncludeData = r.Bool()
}

// PlayC2SPingRequestPacket is Play C2S 0x26.
type PlayC2SPingRequestPacket struct{ Time int64 }

func (p *PlayC2SPingRequestPacket) ID() int32             { return PlayC2SPingRequest }
func (p *PlayC2SPingRequestPacket) Encode(w *java.Writer) { w.Int64(p.Time) }
func (p *PlayC2SPingRequestPacket) Decode(r *java.Reader) { p.Time = r.Int64() }

// PlayC2SPlayerAbilitiesPacket is Play C2S 0x28.
type PlayC2SPlayerAbilitiesPacket struct{ Flags uint8 }

func (p *PlayC2SPlayerAbilitiesPacket) ID() int32             { return PlayC2SPlayerAbilities }
func (p *PlayC2SPlayerAbilitiesPacket) Encode(w *java.Writer) { w.Byte(p.Flags) }
func (p *PlayC2SPlayerAbilitiesPacket) Decode(r *java.Reader) { p.Flags = r.Byte() }

// PlayC2SPlayerActionPacket is Play C2S 0x29.
type PlayC2SPlayerActionPacket struct {
	Action    int32
	Pos       java.Position
	Direction uint8
	Sequence  int32
}

func (p *PlayC2SPlayerActionPacket) ID() int32 { return PlayC2SPlayerAction }
func (p *PlayC2SPlayerActionPacket) Encode(w *java.Writer) {
	w.VarInt(p.Action)
	w.Position(p.Pos)
	w.Byte(p.Direction)
	w.VarInt(p.Sequence)
}
func (p *PlayC2SPlayerActionPacket) Decode(r *java.Reader) {
	p.Action = r.VarInt()
	p.Pos = r.Position()
	p.Direction = r.Byte()
	p.Sequence = r.VarInt()
}

// PlayC2SPlayerCommandPacket is Play C2S 0x2A.
type PlayC2SPlayerCommandPacket struct {
	EntityID int32
	Action   int32
	Data     int32
}

func (p *PlayC2SPlayerCommandPacket) ID() int32 { return PlayC2SPlayerCommand }
func (p *PlayC2SPlayerCommandPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.VarInt(p.Action)
	w.VarInt(p.Data)
}
func (p *PlayC2SPlayerCommandPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Action = r.VarInt()
	p.Data = r.VarInt()
}

// Player input bit flags for PlayC2SPlayerInputPacket (0x2B).
const (
	InputForward  uint8 = 1 << 0
	InputBackward uint8 = 1 << 1
	InputLeft     uint8 = 1 << 2
	InputRight    uint8 = 1 << 3
	InputJump     uint8 = 1 << 4
	InputShift    uint8 = 1 << 5
	InputSprint   uint8 = 1 << 6
)

// PlayC2SPlayerInputPacket is Play C2S 0x2B.
type PlayC2SPlayerInputPacket struct{ Flags uint8 }

func (p *PlayC2SPlayerInputPacket) ID() int32             { return PlayC2SPlayerInput }
func (p *PlayC2SPlayerInputPacket) Encode(w *java.Writer) { w.Byte(p.Flags) }
func (p *PlayC2SPlayerInputPacket) Decode(r *java.Reader) { p.Flags = r.Byte() }

// PlayC2SPlayerLoadedPacket is Play C2S 0x2C.
type PlayC2SPlayerLoadedPacket struct{}

func (p *PlayC2SPlayerLoadedPacket) ID() int32           { return PlayC2SPlayerLoaded }
func (p *PlayC2SPlayerLoadedPacket) Encode(*java.Writer) {}
func (p *PlayC2SPlayerLoadedPacket) Decode(*java.Reader) {}

// PlayC2SPongPacket is Play C2S 0x2D.
type PlayC2SPongPacket struct{ Parameter int32 }

func (p *PlayC2SPongPacket) ID() int32             { return PlayC2SPong }
func (p *PlayC2SPongPacket) Encode(w *java.Writer) { w.Int32(p.Parameter) }
func (p *PlayC2SPongPacket) Decode(r *java.Reader) { p.Parameter = r.Int32() }

// PlayC2SPunchPacket is Play C2S 0x2E (added in 26.3, replaces Swing packet).
type PlayC2SPunchPacket struct{}

func (p *PlayC2SPunchPacket) ID() int32           { return PlayC2SPunch }
func (p *PlayC2SPunchPacket) Encode(*java.Writer) {}
func (p *PlayC2SPunchPacket) Decode(*java.Reader) {}

// PlayC2SRenameItemPacket is Play C2S 0x31.
type PlayC2SRenameItemPacket struct{ Name string }

func (p *PlayC2SRenameItemPacket) ID() int32             { return PlayC2SRenameItem }
func (p *PlayC2SRenameItemPacket) Encode(w *java.Writer) { w.String(p.Name) }
func (p *PlayC2SRenameItemPacket) Decode(r *java.Reader) { p.Name = r.StringMax(256) }

// PlayC2SResourcePackPacket is Play C2S 0x32.
type PlayC2SResourcePackPacket struct {
	UUID   [16]byte
	Action int32
}

func (p *PlayC2SResourcePackPacket) ID() int32 { return PlayC2SResourcePack }
func (p *PlayC2SResourcePackPacket) Encode(w *java.Writer) {
	w.UUID(p.UUID)
	w.VarInt(p.Action)
}
func (p *PlayC2SResourcePackPacket) Decode(r *java.Reader) {
	p.UUID = r.UUID()
	p.Action = r.VarInt()
}

// PlayC2SSeenAdvancementsPacket is Play C2S 0x33.
type PlayC2SSeenAdvancementsPacket struct {
	Action int32
	Tab    string
}

func (p *PlayC2SSeenAdvancementsPacket) ID() int32 { return PlayC2SSeenAdvancements }
func (p *PlayC2SSeenAdvancementsPacket) Encode(w *java.Writer) {
	w.VarInt(p.Action)
	if p.Action == 0 {
		w.String(p.Tab)
	}
}
func (p *PlayC2SSeenAdvancementsPacket) Decode(r *java.Reader) {
	p.Action = r.VarInt()
	if p.Action == 0 {
		p.Tab = r.String()
	}
}

// PlayC2SSelectTradePacket is Play C2S 0x34.
type PlayC2SSelectTradePacket struct{ Item int32 }

func (p *PlayC2SSelectTradePacket) ID() int32             { return PlayC2SSelectTrade }
func (p *PlayC2SSelectTradePacket) Encode(w *java.Writer) { w.VarInt(p.Item) }
func (p *PlayC2SSelectTradePacket) Decode(r *java.Reader) { p.Item = r.VarInt() }

// PlayC2SSetBeaconPacket is Play C2S 0x35.
type PlayC2SSetBeaconPacket struct {
	Primary   java.Optional[int32]
	Secondary java.Optional[int32]
}

func (p *PlayC2SSetBeaconPacket) ID() int32 { return PlayC2SSetBeacon }
func (p *PlayC2SSetBeaconPacket) Encode(w *java.Writer) {
	java.WriteOptional(w, p.Primary, (*java.Writer).VarInt)
	java.WriteOptional(w, p.Secondary, (*java.Writer).VarInt)
}
func (p *PlayC2SSetBeaconPacket) Decode(r *java.Reader) {
	p.Primary = java.ReadOptional(r, (*java.Reader).VarInt)
	p.Secondary = java.ReadOptional(r, (*java.Reader).VarInt)
}

// PlayC2SSetCarriedItemPacket is Play C2S 0x36.
type PlayC2SSetCarriedItemPacket struct{ Slot int16 }

func (p *PlayC2SSetCarriedItemPacket) ID() int32             { return PlayC2SSetCarriedItem }
func (p *PlayC2SSetCarriedItemPacket) Encode(w *java.Writer) { w.Int16(p.Slot) }
func (p *PlayC2SSetCarriedItemPacket) Decode(r *java.Reader) { p.Slot = r.Int16() }

// PlayC2SSetCreativeModeSlotPacket is Play C2S 0x39 (uses length-delimited component patch).
type PlayC2SSetCreativeModeSlotPacket struct {
	SlotNum int16
	Item    ItemStack
}

func (p *PlayC2SSetCreativeModeSlotPacket) ID() int32 { return PlayC2SSetCreativeModeSlot }
func (p *PlayC2SSetCreativeModeSlotPacket) Encode(w *java.Writer) {
	w.Int16(p.SlotNum)
	p.Item.encode(w, true)
}
func (p *PlayC2SSetCreativeModeSlotPacket) Decode(r *java.Reader) {
	p.SlotNum = r.Int16()
	p.Item = decodeItemStack(r, true)
}

// PlayC2SSignUpdatePacket is Play C2S 0x3E (26.3 includes fixed 4 lines and SignTextSlot).
type PlayC2SSignUpdatePacket struct {
	Pos   java.Position
	Lines [4]string
	Slot  int32
}

func (p *PlayC2SSignUpdatePacket) ID() int32 { return PlayC2SSignUpdate }
func (p *PlayC2SSignUpdatePacket) Encode(w *java.Writer) {
	w.Position(p.Pos)
	for _, line := range p.Lines {
		w.String(line)
	}
	w.VarInt(p.Slot)
}
func (p *PlayC2SSignUpdatePacket) Decode(r *java.Reader) {
	p.Pos = r.Position()
	for i := range p.Lines {
		p.Lines[i] = r.StringMax(384)
	}
	p.Slot = r.VarInt()
}

// PlayC2STeleportToEntityPacket is Play C2S 0x40.
type PlayC2STeleportToEntityPacket struct{ UUID [16]byte }

func (p *PlayC2STeleportToEntityPacket) ID() int32             { return PlayC2STeleportToEntity }
func (p *PlayC2STeleportToEntityPacket) Encode(w *java.Writer) { w.UUID(p.UUID) }
func (p *PlayC2STeleportToEntityPacket) Decode(r *java.Reader) { p.UUID = r.UUID() }

// BlockHitResult encodes BlockHitResult.STREAM_CODEC (used by PlayC2SUseItemOn 0x42).
type BlockHitResult struct {
	Pos            java.Position
	Direction      int32
	CursorX        float32
	CursorY        float32
	CursorZ        float32
	Inside         bool
	WorldBorderHit bool
}

func (h BlockHitResult) encode(w *java.Writer) {
	w.Position(h.Pos)
	w.VarInt(h.Direction)
	w.Float32(h.CursorX)
	w.Float32(h.CursorY)
	w.Float32(h.CursorZ)
	w.Bool(h.Inside)
	w.Bool(h.WorldBorderHit)
}

func decodeBlockHitResult(r *java.Reader) BlockHitResult {
	return BlockHitResult{
		Pos:            r.Position(),
		Direction:      r.VarInt(),
		CursorX:        r.Float32(),
		CursorY:        r.Float32(),
		CursorZ:        r.Float32(),
		Inside:         r.Bool(),
		WorldBorderHit: r.Bool(),
	}
}

// PlayC2SUseItemOnPacket is Play C2S 0x42.
type PlayC2SUseItemOnPacket struct {
	Hand     int32
	Hit      BlockHitResult
	Sequence int32
}

func (p *PlayC2SUseItemOnPacket) ID() int32 { return PlayC2SUseItemOn }
func (p *PlayC2SUseItemOnPacket) Encode(w *java.Writer) {
	w.VarInt(p.Hand)
	p.Hit.encode(w)
	w.VarInt(p.Sequence)
}
func (p *PlayC2SUseItemOnPacket) Decode(r *java.Reader) {
	p.Hand = r.VarInt()
	p.Hit = decodeBlockHitResult(r)
	p.Sequence = r.VarInt()
}

// PlayC2SUseItemPacket is Play C2S 0x43.
type PlayC2SUseItemPacket struct {
	Hand     int32
	Sequence int32
	YRot     float32
	XRot     float32
}

func (p *PlayC2SUseItemPacket) ID() int32 { return PlayC2SUseItem }
func (p *PlayC2SUseItemPacket) Encode(w *java.Writer) {
	w.VarInt(p.Hand)
	w.VarInt(p.Sequence)
	w.Float32(p.YRot)
	w.Float32(p.XRot)
}
func (p *PlayC2SUseItemPacket) Decode(r *java.Reader) {
	p.Hand = r.VarInt()
	p.Sequence = r.VarInt()
	p.YRot = r.Float32()
	p.XRot = r.Float32()
}

// PlayC2SCustomClickActionPacket is Play C2S 0x44.
type PlayC2SCustomClickActionPacket struct {
	ActionID string
	Payload  java.Optional[any]
}

func (p *PlayC2SCustomClickActionPacket) ID() int32 { return PlayC2SCustomClickAction }
func (p *PlayC2SCustomClickActionPacket) Encode(w *java.Writer) {
	encodeCustomClickAction(w, p.ActionID, p.Payload)
}
func (p *PlayC2SCustomClickActionPacket) Decode(r *java.Reader) {
	p.ActionID, p.Payload = decodeCustomClickAction(r)
}
