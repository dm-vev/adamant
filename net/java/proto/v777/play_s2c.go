package v777

import "github.com/dm-vev/adamant/net/java"

// PlayS2CBundleDelimiterPacket is Play S2C 0x00 (empty delimiter toggling bundle boundary).
type PlayS2CBundleDelimiterPacket struct{}

func (p *PlayS2CBundleDelimiterPacket) ID() int32           { return PlayS2CBundleDelimiter }
func (p *PlayS2CBundleDelimiterPacket) Encode(*java.Writer) {}
func (p *PlayS2CBundleDelimiterPacket) Decode(*java.Reader) {}

// CommonPlayerSpawnInfo holds dimension/spawn state shared by PlayS2CLogin (0x32)
// and PlayS2CRespawn (0x54).
type CommonPlayerSpawnInfo struct {
	DimensionTypeID   int32
	Dimension         string
	HashedSeed        int64
	GameType          int32
	PreviousGameType  java.Optional[int32]
	IsDebug           bool
	IsFlat            bool
	LastDeathLocation java.Optional[GlobalPos]
	PortalCooldown    int32
	SeaLevel          int32
}

func (c CommonPlayerSpawnInfo) encode(w *java.Writer) {
	w.VarInt(c.DimensionTypeID)
	w.String(c.Dimension)
	w.Int64(c.HashedSeed)
	w.VarInt(c.GameType)
	WriteOptionalVarInt(w, c.PreviousGameType)
	w.Bool(c.IsDebug)
	w.Bool(c.IsFlat)
	java.WriteOptional(w, c.LastDeathLocation, func(w *java.Writer, g GlobalPos) { g.encode(w) })
	w.VarInt(c.PortalCooldown)
	w.VarInt(c.SeaLevel)
}

func decodeCommonPlayerSpawnInfo(r *java.Reader) CommonPlayerSpawnInfo {
	return CommonPlayerSpawnInfo{
		DimensionTypeID:   r.VarInt(),
		Dimension:         r.String(),
		HashedSeed:        r.Int64(),
		GameType:          r.VarInt(),
		PreviousGameType:  ReadOptionalVarInt(r),
		IsDebug:           r.Bool(),
		IsFlat:            r.Bool(),
		LastDeathLocation: java.ReadOptional(r, decodeGlobalPos),
		PortalCooldown:    r.VarInt(),
		SeaLevel:          r.VarInt(),
	}
}

// PlayS2CLoginPacket is Play S2C 0x32 (initial play join state in 26.3).
type PlayS2CLoginPacket struct {
	PlayerID              int32
	Hardcore              bool
	Levels                []string
	MaxPlayers            int32
	ChunkRadius           int32
	SimulationDistance    int32
	ReducedDebugInfo      bool
	ShowDeathScreen       bool
	DoLimitedCrafting     bool
	CommonPlayerSpawnInfo CommonPlayerSpawnInfo
	OnlineMode            bool
	EnforcesSecureChat    bool
}

func (p *PlayS2CLoginPacket) ID() int32 { return PlayS2CLogin }
func (p *PlayS2CLoginPacket) Encode(w *java.Writer) {
	w.Int32(p.PlayerID)
	w.Bool(p.Hardcore)
	java.WriteSlice(w, p.Levels, (*java.Writer).String)
	w.VarInt(p.MaxPlayers)
	w.VarInt(p.ChunkRadius)
	w.VarInt(p.SimulationDistance)
	w.Bool(p.ReducedDebugInfo)
	w.Bool(p.ShowDeathScreen)
	w.Bool(p.DoLimitedCrafting)
	p.CommonPlayerSpawnInfo.encode(w)
	w.Bool(p.OnlineMode)
	w.Bool(p.EnforcesSecureChat)
}
func (p *PlayS2CLoginPacket) Decode(r *java.Reader) {
	p.PlayerID = r.Int32()
	p.Hardcore = r.Bool()
	p.Levels = java.ReadSlice(r, 256, (*java.Reader).String)
	p.MaxPlayers = r.VarInt()
	p.ChunkRadius = r.VarInt()
	p.SimulationDistance = r.VarInt()
	p.ReducedDebugInfo = r.Bool()
	p.ShowDeathScreen = r.Bool()
	p.DoLimitedCrafting = r.Bool()
	p.CommonPlayerSpawnInfo = decodeCommonPlayerSpawnInfo(r)
	p.OnlineMode = r.Bool()
	p.EnforcesSecureChat = r.Bool()
}

// PlayS2CRespawnPacket is Play S2C 0x54.
type PlayS2CRespawnPacket struct {
	CommonPlayerSpawnInfo CommonPlayerSpawnInfo
	DataToKeep            uint8
}

func (p *PlayS2CRespawnPacket) ID() int32 { return PlayS2CRespawn }
func (p *PlayS2CRespawnPacket) Encode(w *java.Writer) {
	p.CommonPlayerSpawnInfo.encode(w)
	w.Byte(p.DataToKeep)
}
func (p *PlayS2CRespawnPacket) Decode(r *java.Reader) {
	p.CommonPlayerSpawnInfo = decodeCommonPlayerSpawnInfo(r)
	p.DataToKeep = r.Byte()
}

// PlayS2CChangeDifficultyPacket is Play S2C 0x0A.
type PlayS2CChangeDifficultyPacket struct {
	Difficulty uint8
	Locked     bool
}

func (p *PlayS2CChangeDifficultyPacket) ID() int32 { return PlayS2CChangeDifficulty }
func (p *PlayS2CChangeDifficultyPacket) Encode(w *java.Writer) {
	w.VarInt(int32(p.Difficulty))
	w.Bool(p.Locked)
}
func (p *PlayS2CChangeDifficultyPacket) Decode(r *java.Reader) {
	d := r.VarInt()
	if d < 0 || d > 3 {
		r.Failf("v777: invalid difficulty %d", d)
		return
	}
	p.Difficulty = uint8(d)
	p.Locked = r.Bool()
}

// PlayS2CPlayerPositionPacket is Play S2C 0x49.
type PlayS2CPlayerPositionPacket struct {
	TeleportID int32
	Change     PositionMoveRotation
	Relatives  int32
}

func (p *PlayS2CPlayerPositionPacket) ID() int32 { return PlayS2CPlayerPosition }
func (p *PlayS2CPlayerPositionPacket) Encode(w *java.Writer) {
	w.VarInt(p.TeleportID)
	p.Change.encode(w)
	w.Int32(p.Relatives)
}
func (p *PlayS2CPlayerPositionPacket) Decode(r *java.Reader) {
	p.TeleportID = r.VarInt()
	p.Change = decodePositionMoveRotation(r)
	p.Relatives = r.Int32()
}

// PlayS2CPlayerRotationPacket is Play S2C 0x4A.
type PlayS2CPlayerRotationPacket struct {
	YRot      float32
	RelativeY bool
	XRot      float32
	RelativeX bool
}

func (p *PlayS2CPlayerRotationPacket) ID() int32 { return PlayS2CPlayerRotation }
func (p *PlayS2CPlayerRotationPacket) Encode(w *java.Writer) {
	w.Float32(p.YRot)
	w.Bool(p.RelativeY)
	w.Float32(p.XRot)
	w.Bool(p.RelativeX)
}
func (p *PlayS2CPlayerRotationPacket) Decode(r *java.Reader) {
	p.YRot = r.Float32()
	p.RelativeY = r.Bool()
	p.XRot = r.Float32()
	p.RelativeX = r.Bool()
}

// PlayS2CPlayerAbilitiesPacket is Play S2C 0x41.
type PlayS2CPlayerAbilitiesPacket struct {
	Flags        uint8
	FlyingSpeed  float32
	WalkingSpeed float32
}

func (p *PlayS2CPlayerAbilitiesPacket) ID() int32 { return PlayS2CPlayerAbilities }
func (p *PlayS2CPlayerAbilitiesPacket) Encode(w *java.Writer) {
	w.Byte(p.Flags)
	w.Float32(p.FlyingSpeed)
	w.Float32(p.WalkingSpeed)
}
func (p *PlayS2CPlayerAbilitiesPacket) Decode(r *java.Reader) {
	p.Flags = r.Byte()
	p.FlyingSpeed = r.Float32()
	p.WalkingSpeed = r.Float32()
}

// PlayS2CSetDefaultSpawnPositionPacket is Play S2C 0x63.
type PlayS2CSetDefaultSpawnPositionPacket struct {
	RespawnData GlobalPos
	Yaw         float32
	Pitch       float32
}

func (p *PlayS2CSetDefaultSpawnPositionPacket) ID() int32 { return PlayS2CSetDefaultSpawnPosition }
func (p *PlayS2CSetDefaultSpawnPositionPacket) Encode(w *java.Writer) {
	p.RespawnData.encode(w)
	w.Float32(p.Yaw)
	w.Float32(p.Pitch)
}
func (p *PlayS2CSetDefaultSpawnPositionPacket) Decode(r *java.Reader) {
	p.RespawnData = decodeGlobalPos(r)
	p.Yaw = r.Float32()
	p.Pitch = r.Float32()
}

// ClockNetworkState is one world clock entry in PlayS2CSetTime (0x73).
type ClockNetworkState struct {
	ClockID     int32
	TotalTicks  int64
	PartialTick float32
	Rate        float32
}

// PlayS2CSetTimePacket is Play S2C 0x73 (world-clock map format in 26.3).
type PlayS2CSetTimePacket struct {
	GameTime    int64
	ClockStates []ClockNetworkState
}

func (p *PlayS2CSetTimePacket) ID() int32 { return PlayS2CSetTime }
func (p *PlayS2CSetTimePacket) Encode(w *java.Writer) {
	w.Int64(p.GameTime)
	java.WriteSlice(w, p.ClockStates, func(w *java.Writer, c ClockNetworkState) {
		w.VarInt(c.ClockID)
		w.VarLong(c.TotalTicks)
		w.Float32(c.PartialTick)
		w.Float32(c.Rate)
	})
}
func (p *PlayS2CSetTimePacket) Decode(r *java.Reader) {
	p.GameTime = r.Int64()
	p.ClockStates = java.ReadSlice(r, 64, func(r *java.Reader) ClockNetworkState {
		return ClockNetworkState{
			ClockID:     r.VarInt(),
			TotalTicks:  r.VarLong(),
			PartialTick: r.Float32(),
			Rate:        r.Float32(),
		}
	})
}

// PlayS2CSetHealthPacket is Play S2C 0x6A.
type PlayS2CSetHealthPacket struct {
	Health     float32
	Food       int32
	Saturation float32
}

func (p *PlayS2CSetHealthPacket) ID() int32 { return PlayS2CSetHealth }
func (p *PlayS2CSetHealthPacket) Encode(w *java.Writer) {
	w.Float32(p.Health)
	w.VarInt(p.Food)
	w.Float32(p.Saturation)
}
func (p *PlayS2CSetHealthPacket) Decode(r *java.Reader) {
	p.Health = r.Float32()
	p.Food = r.VarInt()
	p.Saturation = r.Float32()
}

// PlayS2CSetExperiencePacket is Play S2C 0x69.
type PlayS2CSetExperiencePacket struct {
	Progress        float32
	ExperienceLevel int32
	TotalExperience int32
}

func (p *PlayS2CSetExperiencePacket) ID() int32 { return PlayS2CSetExperience }
func (p *PlayS2CSetExperiencePacket) Encode(w *java.Writer) {
	w.Float32(p.Progress)
	w.VarInt(p.ExperienceLevel)
	w.VarInt(p.TotalExperience)
}
func (p *PlayS2CSetExperiencePacket) Decode(r *java.Reader) {
	p.Progress = r.Float32()
	p.ExperienceLevel = r.VarInt()
	p.TotalExperience = r.VarInt()
}

// PlayS2CSetHeldSlotPacket is Play S2C 0x6B.
type PlayS2CSetHeldSlotPacket struct{ Slot int32 }

func (p *PlayS2CSetHeldSlotPacket) ID() int32             { return PlayS2CSetHeldSlot }
func (p *PlayS2CSetHeldSlotPacket) Encode(w *java.Writer) { w.VarInt(p.Slot) }
func (p *PlayS2CSetHeldSlotPacket) Decode(r *java.Reader) { p.Slot = r.VarInt() }

// PlayS2CAddEntityPacket is Play S2C 0x01 (uses 26.3 LpVec3 velocity and Pitch-before-Yaw).
type PlayS2CAddEntityPacket struct {
	EntityID int32
	UUID     [16]byte
	TypeID   int32
	Pos      Vec3
	Movement Vec3
	XRot     float32
	YRot     float32
	YHeadRot float32
	Data     int32
}

func (p *PlayS2CAddEntityPacket) ID() int32 { return PlayS2CAddEntity }
func (p *PlayS2CAddEntityPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.UUID(p.UUID)
	w.VarInt(p.TypeID)
	p.Pos.encode(w)
	EncodeLpVec3(w, p.Movement)
	w.Angle(p.XRot)
	w.Angle(p.YRot)
	w.Angle(p.YHeadRot)
	w.VarInt(p.Data)
}
func (p *PlayS2CAddEntityPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.UUID = r.UUID()
	p.TypeID = r.VarInt()
	p.Pos = decodeVec3(r)
	p.Movement = DecodeLpVec3(r)
	p.XRot = r.Angle()
	p.YRot = r.Angle()
	p.YHeadRot = r.Angle()
	p.Data = r.VarInt()
}

// PlayS2CRemoveEntitiesPacket is Play S2C 0x4E.
type PlayS2CRemoveEntitiesPacket struct{ EntityIDs []int32 }

func (p *PlayS2CRemoveEntitiesPacket) ID() int32 { return PlayS2CRemoveEntities }
func (p *PlayS2CRemoveEntitiesPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.EntityIDs, (*java.Writer).VarInt)
}
func (p *PlayS2CRemoveEntitiesPacket) Decode(r *java.Reader) {
	p.EntityIDs = java.ReadSlice(r, 65536, (*java.Reader).VarInt)
}

// PlayS2CSetEntityDataPacket is Play S2C 0x65.
type PlayS2CSetEntityDataPacket struct {
	EntityID int32
	Items    []EntityDataEntry
}

func (p *PlayS2CSetEntityDataPacket) ID() int32 { return PlayS2CSetEntityData }
func (p *PlayS2CSetEntityDataPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	for _, it := range p.Items {
		it.encode(w)
	}
	w.Byte(0xFF)
}
func (p *PlayS2CSetEntityDataPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	var items []EntityDataEntry
	for r.Err() == nil {
		idx := r.Byte()
		if r.Err() != nil || idx == 0xFF {
			break
		}
		items = append(items, decodeEntityDataEntry(r, idx))
	}
	p.Items = items
}

// PlayS2CMoveEntityPosPacket is Play S2C 0x36 (26.3 VecDelta encoding).
type PlayS2CMoveEntityPosPacket struct {
	EntityID int32
	Delta    VecDelta
	OnGround bool
}

func (p *PlayS2CMoveEntityPosPacket) ID() int32 { return PlayS2CMoveEntityPos }
func (p *PlayS2CMoveEntityPosPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	p.Delta.encode(w, p.OnGround)
}
func (p *PlayS2CMoveEntityPosPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Delta, p.OnGround = decodeVecDelta(r)
}

// PlayS2CMoveEntityPosRotPacket is Play S2C 0x37.
type PlayS2CMoveEntityPosRotPacket struct {
	EntityID int32
	Delta    VecDelta
	OnGround bool
	YRot     float32
	XRot     float32
}

func (p *PlayS2CMoveEntityPosRotPacket) ID() int32 { return PlayS2CMoveEntityPosRot }
func (p *PlayS2CMoveEntityPosRotPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	p.Delta.encode(w, p.OnGround)
	w.Angle(p.YRot)
	w.Angle(p.XRot)
}
func (p *PlayS2CMoveEntityPosRotPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Delta, p.OnGround = decodeVecDelta(r)
	p.YRot = r.Angle()
	p.XRot = r.Angle()
}

// PlayS2CMoveEntityRotPacket is Play S2C 0x39 (26.3 writes OnGround BEFORE YRot, XRot).
type PlayS2CMoveEntityRotPacket struct {
	EntityID int32
	OnGround bool
	YRot     float32
	XRot     float32
}

func (p *PlayS2CMoveEntityRotPacket) ID() int32 { return PlayS2CMoveEntityRot }
func (p *PlayS2CMoveEntityRotPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.Bool(p.OnGround)
	w.Angle(p.YRot)
	w.Angle(p.XRot)
}
func (p *PlayS2CMoveEntityRotPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.OnGround = r.Bool()
	p.YRot = r.Angle()
	p.XRot = r.Angle()
}

// PlayS2CTeleportEntityPacket is Play S2C 0x80.
type PlayS2CTeleportEntityPacket struct {
	EntityID  int32
	Change    PositionMoveRotation
	Relatives int32
	OnGround  bool
}

func (p *PlayS2CTeleportEntityPacket) ID() int32 { return PlayS2CTeleportEntity }
func (p *PlayS2CTeleportEntityPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	p.Change.encode(w)
	w.Int32(p.Relatives)
	w.Bool(p.OnGround)
}
func (p *PlayS2CTeleportEntityPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Change = decodePositionMoveRotation(r)
	p.Relatives = r.Int32()
	p.OnGround = r.Bool()
}

// PositionStep is one waypoint inside a Stepped PositionPath.
type PositionStep struct {
	Pos        Vec3
	TickOffset int32
}

// PositionPath encodes 26.3 PositionPath (Type 0 = Linear EndPosition; Type 1 = Stepped Steps).
type PositionPath struct {
	Type        int32
	EndPosition Vec3
	Steps       []PositionStep
}

func (p PositionPath) encode(w *java.Writer) {
	w.VarInt(p.Type)
	if p.Type == 1 {
		java.WriteSlice(w, p.Steps, func(w *java.Writer, s PositionStep) {
			s.Pos.encode(w)
			w.VarInt(s.TickOffset)
		})
		return
	}
	p.EndPosition.encode(w)
}

func decodePositionPath(r *java.Reader) PositionPath {
	t := r.VarInt()
	if t == 1 {
		steps := java.ReadSlice(r, 1024, func(r *java.Reader) PositionStep {
			return PositionStep{Pos: decodeVec3(r), TickOffset: r.VarInt()}
		})
		var end Vec3
		if len(steps) > 0 {
			end = steps[len(steps)-1].Pos
		}
		return PositionPath{Type: 1, EndPosition: end, Steps: steps}
	}
	return PositionPath{Type: 0, EndPosition: decodeVec3(r)}
}

// EncodePositionPath writes a PositionPath.
func EncodePositionPath(w *java.Writer, p PositionPath) { p.encode(w) }

// DecodePositionPath reads a PositionPath.
func DecodePositionPath(r *java.Reader) PositionPath { return decodePositionPath(r) }

// PlayS2CEntityPositionSyncPacket is Play S2C 0x23 (26.3 PositionPath variant).
// YHeadRot is only encoded on protocol 778+ (Java 26.4+).
type PlayS2CEntityPositionSyncPacket struct {
	EntityID int32
	Position PositionPath
	YRot     float32
	XRot     float32
	YHeadRot float32
	OnGround bool
}

func (p *PlayS2CEntityPositionSyncPacket) ID() int32 { return PlayS2CEntityPositionSync }
func (p *PlayS2CEntityPositionSyncPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	p.Position.encode(w)
	w.Float32(p.YRot)
	w.Float32(p.XRot)
	w.Bool(p.OnGround)
}
func (p *PlayS2CEntityPositionSyncPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Position = decodePositionPath(r)
	p.YRot = r.Float32()
	p.XRot = r.Float32()
	p.OnGround = r.Bool()
}

// PlayS2CRotateHeadPacket is Play S2C 0x55.
type PlayS2CRotateHeadPacket struct {
	EntityID int32
	YHeadRot float32
}

func (p *PlayS2CRotateHeadPacket) ID() int32 { return PlayS2CRotateHead }
func (p *PlayS2CRotateHeadPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.Angle(p.YHeadRot)
}
func (p *PlayS2CRotateHeadPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.YHeadRot = r.Angle()
}

// PlayS2CSetEntityMotionPacket is Play S2C 0x67 (26.3 LpVec3 encoding).
type PlayS2CSetEntityMotionPacket struct {
	EntityID int32
	Movement Vec3
}

func (p *PlayS2CSetEntityMotionPacket) ID() int32 { return PlayS2CSetEntityMotion }
func (p *PlayS2CSetEntityMotionPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	EncodeLpVec3(w, p.Movement)
}
func (p *PlayS2CSetEntityMotionPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Movement = DecodeLpVec3(r)
}

// EquipmentEntry pairs an EquipmentSlot ordinal (0..7) with an ItemStack.
type EquipmentEntry struct {
	Slot uint8
	Item ItemStack
}

// PlayS2CSetEquipmentPacket is Play S2C 0x68.
type PlayS2CSetEquipmentPacket struct {
	EntityID int32
	Slots    []EquipmentEntry
}

func (p *PlayS2CSetEquipmentPacket) ID() int32 { return PlayS2CSetEquipment }
func (p *PlayS2CSetEquipmentPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	for i, eq := range p.Slots {
		slot := eq.Slot & 0x7F
		if i+1 < len(p.Slots) {
			slot |= 0x80
		}
		w.Byte(slot)
		eq.Item.encode(w, false)
	}
}
func (p *PlayS2CSetEquipmentPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	var out []EquipmentEntry
	for r.Err() == nil {
		raw := r.Byte()
		item := decodeItemStack(r, false)
		out = append(out, EquipmentEntry{Slot: raw & 0x7F, Item: item})
		if raw&0x80 == 0 {
			break
		}
	}
	p.Slots = out
}

// PlayS2CSetEntityLinkPacket is Play S2C 0x66.
type PlayS2CSetEntityLinkPacket struct {
	SourceID int32
	DestID   int32
}

func (p *PlayS2CSetEntityLinkPacket) ID() int32 { return PlayS2CSetEntityLink }
func (p *PlayS2CSetEntityLinkPacket) Encode(w *java.Writer) {
	w.Int32(p.SourceID)
	w.Int32(p.DestID)
}
func (p *PlayS2CSetEntityLinkPacket) Decode(r *java.Reader) {
	p.SourceID = r.Int32()
	p.DestID = r.Int32()
}

// PlayS2CSetPassengersPacket is Play S2C 0x6D.
type PlayS2CSetPassengersPacket struct {
	VehicleID  int32
	Passengers []int32
}

func (p *PlayS2CSetPassengersPacket) ID() int32 { return PlayS2CSetPassengers }
func (p *PlayS2CSetPassengersPacket) Encode(w *java.Writer) {
	w.VarInt(p.VehicleID)
	java.WriteSlice(w, p.Passengers, (*java.Writer).VarInt)
}
func (p *PlayS2CSetPassengersPacket) Decode(r *java.Reader) {
	p.VehicleID = r.VarInt()
	p.Passengers = java.ReadSlice(r, 256, (*java.Reader).VarInt)
}

// PlayS2CMoveVehiclePacket is Play S2C 0x3A.
type PlayS2CMoveVehiclePacket struct {
	PosRot PositionAndRotation
}

func (p *PlayS2CMoveVehiclePacket) ID() int32             { return PlayS2CMoveVehicle }
func (p *PlayS2CMoveVehiclePacket) Encode(w *java.Writer) { p.PosRot.encode(w) }
func (p *PlayS2CMoveVehiclePacket) Decode(r *java.Reader) { p.PosRot = decodePositionAndRotation(r) }

// AttributeModifier encodes AttributeModifier.STREAM_CODEC.
type AttributeModifier struct {
	ID        string
	Amount    float64
	Operation uint8
}

// AttributeSnapshot encodes ClientboundUpdateAttributesPacket.AttributeSnapshot.
type AttributeSnapshot struct {
	AttributeID int32
	Base        float64
	Modifiers   []AttributeModifier
}

// PlayS2CUpdateAttributesPacket is Play S2C 0x86.
type PlayS2CUpdateAttributesPacket struct {
	EntityID   int32
	Attributes []AttributeSnapshot
}

func (p *PlayS2CUpdateAttributesPacket) ID() int32 { return PlayS2CUpdateAttributes }
func (p *PlayS2CUpdateAttributesPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	java.WriteSlice(w, p.Attributes, func(w *java.Writer, a AttributeSnapshot) {
		w.VarInt(a.AttributeID)
		w.Float64(a.Base)
		java.WriteSlice(w, a.Modifiers, func(w *java.Writer, m AttributeModifier) {
			w.String(m.ID)
			w.Float64(m.Amount)
			w.VarInt(int32(m.Operation))
		})
	})
}
func (p *PlayS2CUpdateAttributesPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Attributes = java.ReadSlice(r, 256, func(r *java.Reader) AttributeSnapshot {
		return AttributeSnapshot{
			AttributeID: r.VarInt(),
			Base:        r.Float64(),
			Modifiers: java.ReadSlice(r, 256, func(r *java.Reader) AttributeModifier {
				id := r.String()
				amt := r.Float64()
				op := r.VarInt()
				if op < 0 || op > 2 {
					r.Failf("v777: invalid attribute modifier operation %d", op)
					return AttributeModifier{}
				}
				return AttributeModifier{ID: id, Amount: amt, Operation: uint8(op)}
			}),
		}
	})
}

// PlayS2CUpdateMobEffectPacket is Play S2C 0x87.
type PlayS2CUpdateMobEffectPacket struct {
	EntityID      int32
	EffectID      int32
	Amplifier     int32
	DurationTicks int32
	Flags         uint8
}

func (p *PlayS2CUpdateMobEffectPacket) ID() int32 { return PlayS2CUpdateMobEffect }
func (p *PlayS2CUpdateMobEffectPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.VarInt(p.EffectID)
	w.VarInt(p.Amplifier)
	w.VarInt(p.DurationTicks)
	w.Byte(p.Flags)
}
func (p *PlayS2CUpdateMobEffectPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.EffectID = r.VarInt()
	p.Amplifier = r.VarInt()
	p.DurationTicks = r.VarInt()
	p.Flags = r.Byte()
}

// PlayS2CRemoveMobEffectPacket is Play S2C 0x4F.
type PlayS2CRemoveMobEffectPacket struct {
	EntityID int32
	EffectID int32
}

func (p *PlayS2CRemoveMobEffectPacket) ID() int32 { return PlayS2CRemoveMobEffect }
func (p *PlayS2CRemoveMobEffectPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.VarInt(p.EffectID)
}
func (p *PlayS2CRemoveMobEffectPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.EffectID = r.VarInt()
}

// PlayS2CEntityEventPacket is Play S2C 0x22.
type PlayS2CEntityEventPacket struct {
	EntityID int32
	EventID  int8
}

func (p *PlayS2CEntityEventPacket) ID() int32 { return PlayS2CEntityEvent }
func (p *PlayS2CEntityEventPacket) Encode(w *java.Writer) {
	w.Int32(p.EntityID)
	w.Int8(p.EventID)
}
func (p *PlayS2CEntityEventPacket) Decode(r *java.Reader) {
	p.EntityID = r.Int32()
	p.EventID = r.Int8()
}

// PlayS2CHurtAnimationPacket is Play S2C 0x2B.
type PlayS2CHurtAnimationPacket struct {
	EntityID int32
	Yaw      float32
}

func (p *PlayS2CHurtAnimationPacket) ID() int32 { return PlayS2CHurtAnimation }
func (p *PlayS2CHurtAnimationPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.Float32(p.Yaw)
}
func (p *PlayS2CHurtAnimationPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Yaw = r.Float32()
}

// PlayS2CDamageEventPacket is Play S2C 0x19.
type PlayS2CDamageEventPacket struct {
	EntityID       int32
	SourceTypeID   int32
	SourceCauseID  java.Optional[int32]
	SourceDirectID java.Optional[int32]
	SourcePosition java.Optional[Vec3]
}

func (p *PlayS2CDamageEventPacket) ID() int32 { return PlayS2CDamageEvent }
func (p *PlayS2CDamageEventPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.VarInt(p.SourceTypeID)
	WriteOptionalVarInt(w, p.SourceCauseID)
	WriteOptionalVarInt(w, p.SourceDirectID)
	java.WriteOptional(w, p.SourcePosition, func(w *java.Writer, v Vec3) { v.encode(w) })
}
func (p *PlayS2CDamageEventPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.SourceTypeID = r.VarInt()
	p.SourceCauseID = ReadOptionalVarInt(r)
	p.SourceDirectID = ReadOptionalVarInt(r)
	p.SourcePosition = java.ReadOptional(r, decodeVec3)
}

// PlayS2CAnimatePacket is Play S2C 0x02.
type PlayS2CAnimatePacket struct {
	EntityID int32
	Action   uint8
}

func (p *PlayS2CAnimatePacket) ID() int32 { return PlayS2CAnimate }
func (p *PlayS2CAnimatePacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.Byte(p.Action)
}
func (p *PlayS2CAnimatePacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Action = r.Byte()
}

// PlayS2CSwingAnimationPacket is Play S2C 0x7B (added in 26.3).
type PlayS2CSwingAnimationPacket struct {
	EntityID    int32
	Hand        int32
	SwingTypeID int32
	Duration    int32
}

func (p *PlayS2CSwingAnimationPacket) ID() int32 { return PlayS2CSwingAnimation }
func (p *PlayS2CSwingAnimationPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.VarInt(p.Hand)
	w.VarInt(p.SwingTypeID)
	w.VarInt(p.Duration)
}
func (p *PlayS2CSwingAnimationPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.Hand = r.VarInt()
	p.SwingTypeID = r.VarInt()
	p.Duration = r.VarInt()
}

// PlayS2CTakeItemEntityPacket is Play S2C 0x7F.
type PlayS2CTakeItemEntityPacket struct {
	ItemID   int32
	PlayerID int32
	Amount   int32
}

func (p *PlayS2CTakeItemEntityPacket) ID() int32 { return PlayS2CTakeItemEntity }
func (p *PlayS2CTakeItemEntityPacket) Encode(w *java.Writer) {
	w.VarInt(p.ItemID)
	w.VarInt(p.PlayerID)
	w.VarInt(p.Amount)
}
func (p *PlayS2CTakeItemEntityPacket) Decode(r *java.Reader) {
	p.ItemID = r.VarInt()
	p.PlayerID = r.VarInt()
	p.Amount = r.VarInt()
}

// PlayS2CProjectilePowerPacket is Play S2C 0x8A.
type PlayS2CProjectilePowerPacket struct {
	EntityID          int32
	AccelerationPower float64
}

func (p *PlayS2CProjectilePowerPacket) ID() int32 { return PlayS2CProjectilePower }
func (p *PlayS2CProjectilePowerPacket) Encode(w *java.Writer) {
	w.VarInt(p.EntityID)
	w.Float64(p.AccelerationPower)
}
func (p *PlayS2CProjectilePowerPacket) Decode(r *java.Reader) {
	p.EntityID = r.VarInt()
	p.AccelerationPower = r.Float64()
}

// RemoteChatSessionData encodes RemoteChatSession.Data.STREAM_CODEC in PlayerInfoUpdate
// and PlayC2SChatSessionUpdate.
type RemoteChatSessionData struct {
	SessionID    [16]byte
	ExpiresAt    int64
	PublicKey    []byte
	KeySignature []byte
}

func (d RemoteChatSessionData) encode(w *java.Writer) {
	w.UUID(d.SessionID)
	w.Int64(d.ExpiresAt)
	w.ByteArray(d.PublicKey)
	w.ByteArray(d.KeySignature)
}

func decodeRemoteChatSessionData(r *java.Reader) RemoteChatSessionData {
	return RemoteChatSessionData{
		SessionID:    r.UUID(),
		ExpiresAt:    r.Int64(),
		PublicKey:    r.ByteArrayMax(512),
		KeySignature: r.ByteArrayMax(4096),
	}
}

// PlayerInfoEntry holds fields gated by the parent packet's Actions bitmask.
type PlayerInfoEntry struct {
	ProfileID   [16]byte
	Name        string
	Properties  []ProfileProperty
	ChatSession java.Optional[RemoteChatSessionData]
	GameMode    int32
	Listed      bool
	Latency     int32
	DisplayName java.Optional[any]
	ListOrder   int32
	ShowHat     bool
}

func (e PlayerInfoEntry) encode(w *java.Writer, actions uint8) {
	w.UUID(e.ProfileID)
	if actions&PlayerInfoAddPlayer != 0 {
		w.String(e.Name)
		encodeProfileProperties(w, e.Properties)
	}
	if actions&PlayerInfoInitializeChat != 0 {
		java.WriteOptional(w, e.ChatSession, func(w *java.Writer, d RemoteChatSessionData) { d.encode(w) })
	}
	if actions&PlayerInfoUpdateGameMode != 0 {
		w.VarInt(e.GameMode)
	}
	if actions&PlayerInfoUpdateListed != 0 {
		w.Bool(e.Listed)
	}
	if actions&PlayerInfoUpdateLatency != 0 {
		w.VarInt(e.Latency)
	}
	if actions&PlayerInfoUpdateDisplayName != 0 {
		java.WriteOptional(w, e.DisplayName, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
	}
	if actions&PlayerInfoUpdateListOrder != 0 {
		w.VarInt(e.ListOrder)
	}
	if actions&PlayerInfoUpdateHat != 0 {
		w.Bool(e.ShowHat)
	}
}

func decodePlayerInfoEntry(r *java.Reader, actions uint8) PlayerInfoEntry {
	e := PlayerInfoEntry{ProfileID: r.UUID()}
	if actions&PlayerInfoAddPlayer != 0 {
		e.Name = r.StringMax(16)
		e.Properties = decodeProfileProperties(r)
	}
	if actions&PlayerInfoInitializeChat != 0 {
		e.ChatSession = java.ReadOptional(r, decodeRemoteChatSessionData)
	}
	if actions&PlayerInfoUpdateGameMode != 0 {
		e.GameMode = r.VarInt()
	}
	if actions&PlayerInfoUpdateListed != 0 {
		e.Listed = r.Bool()
	}
	if actions&PlayerInfoUpdateLatency != 0 {
		e.Latency = r.VarInt()
	}
	if actions&PlayerInfoUpdateDisplayName != 0 {
		e.DisplayName = java.ReadOptional(r, (*java.Reader).NetworkNBT)
	}
	if actions&PlayerInfoUpdateListOrder != 0 {
		e.ListOrder = r.VarInt()
	}
	if actions&PlayerInfoUpdateHat != 0 {
		e.ShowHat = r.Bool()
	}
	return e
}

// PlayS2CPlayerInfoUpdatePacket is Play S2C 0x47.
type PlayS2CPlayerInfoUpdatePacket struct {
	Actions uint8
	Entries []PlayerInfoEntry
}

func (p *PlayS2CPlayerInfoUpdatePacket) ID() int32 { return PlayS2CPlayerInfoUpdate }
func (p *PlayS2CPlayerInfoUpdatePacket) Encode(w *java.Writer) {
	w.Byte(p.Actions)
	java.WriteSlice(w, p.Entries, func(w *java.Writer, e PlayerInfoEntry) {
		e.encode(w, p.Actions)
	})
}
func (p *PlayS2CPlayerInfoUpdatePacket) Decode(r *java.Reader) {
	p.Actions = r.Byte()
	p.Entries = java.ReadSlice(r, 4096, func(r *java.Reader) PlayerInfoEntry {
		return decodePlayerInfoEntry(r, p.Actions)
	})
}

// PlayS2CPlayerInfoRemovePacket is Play S2C 0x46.
type PlayS2CPlayerInfoRemovePacket struct{ ProfileIDs [][16]byte }

func (p *PlayS2CPlayerInfoRemovePacket) ID() int32 { return PlayS2CPlayerInfoRemove }
func (p *PlayS2CPlayerInfoRemovePacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.ProfileIDs, (*java.Writer).UUID)
}
func (p *PlayS2CPlayerInfoRemovePacket) Decode(r *java.Reader) {
	p.ProfileIDs = java.ReadSlice(r, 4096, (*java.Reader).UUID)
}
