package v777

import (
	"math"

	"github.com/dm-vev/adamant/net/java"
)

// Packet is a protocol 777 packet with an ID and binary codec.
type Packet interface {
	ID() int32
	Encode(w *java.Writer)
	Decode(r *java.Reader)
}

// WritePacket encodes p and sends it on c.
func WritePacket(c *java.Conn, p Packet) error {
	var w java.Writer
	p.Encode(&w)
	if err := w.Err(); err != nil {
		return err
	}
	return c.WritePacket(p.ID(), w.B)
}

// WriteOptionalVarInt writes Mojang's OPTIONAL_VAR_INT encoding (0 = absent,
// v+1 = present).
func WriteOptionalVarInt(w *java.Writer, opt java.Optional[int32]) {
	if !opt.Set {
		w.VarInt(0)
		return
	}
	w.VarInt(opt.Val + 1)
}

// ReadOptionalVarInt reads Mojang's OPTIONAL_VAR_INT encoding (0 = absent,
// v-1 = present).
func ReadOptionalVarInt(r *java.Reader) java.Optional[int32] {
	v := r.VarInt()
	if r.Err() != nil || v == 0 {
		return java.Optional[int32]{}
	}
	return java.Some(v - 1)
}

// SectionPos is a packed chunk section coordinate (22-bit X, 20-bit Y, 22-bit Z).
type SectionPos struct {
	X, Y, Z int32
}

// Pack encodes s into the 64-bit wire layout: X(22) | Z(22) | Y(20).
func (s SectionPos) Pack() int64 {
	return (int64(s.X)&0x3FFFFF)<<42 | (int64(s.Z)&0x3FFFFF)<<20 | (int64(s.Y) & 0xFFFFF)
}

// UnpackSectionPos decodes a 64-bit packed section coordinate.
func UnpackSectionPos(v int64) SectionPos {
	return SectionPos{
		X: int32(v >> 42),
		Y: int32((v << 44) >> 44),
		Z: int32((v << 22) >> 42),
	}
}

// ChunkPos is a 64-bit packed chunk coordinate (int32 Z << 32 | uint32 X).
type ChunkPos struct {
	X, Z int32
}

// Pack encodes c as (int64(Z) << 32) | uint32(X).
func (c ChunkPos) Pack() int64 {
	return (int64(c.Z) << 32) | int64(uint32(c.X))
}

// UnpackChunkPos decodes a packed ChunkPos.
func UnpackChunkPos(v int64) ChunkPos {
	return ChunkPos{X: int32(uint32(v)), Z: int32(v >> 32)}
}

// GlobalPos is a dimension identifier paired with a block position.
type GlobalPos struct {
	Dimension string
	Pos       java.Position
}

// EncodeGlobalPos writes a GlobalPos (dimension identifier + block position).
func EncodeGlobalPos(w *java.Writer, g GlobalPos) { g.encode(w) }

// DecodeGlobalPos reads a GlobalPos.
func DecodeGlobalPos(r *java.Reader) GlobalPos { return decodeGlobalPos(r) }

func (g GlobalPos) encode(w *java.Writer) {
	w.String(g.Dimension)
	w.Position(g.Pos)
}

func decodeGlobalPos(r *java.Reader) GlobalPos {
	return GlobalPos{Dimension: r.String(), Pos: r.Position()}
}

// Vec3 is a 3D double-precision vector (24 bytes on the wire).
type Vec3 struct {
	X, Y, Z float64
}

// EncodeVec3 writes v as 3 big-endian float64 coordinates.
func EncodeVec3(w *java.Writer, v Vec3) { v.encode(w) }

// DecodeVec3 reads 3 big-endian float64 coordinates into a Vec3.
func DecodeVec3(r *java.Reader) Vec3 { return decodeVec3(r) }

func (v Vec3) encode(w *java.Writer) {
	w.Float64(v.X)
	w.Float64(v.Y)
	w.Float64(v.Z)
}

func decodeVec3(r *java.Reader) Vec3 {
	return Vec3{X: r.Float64(), Y: r.Float64(), Z: r.Float64()}
}

// PositionMoveRotation is a full position, velocity, and rotation snapshot.
type PositionMoveRotation struct {
	Pos   Vec3
	Delta Vec3
	Yaw   float32
	Pitch float32
}

// EncodePositionMoveRotation writes p in standard Mojang PositionMoveRotation order.
func EncodePositionMoveRotation(w *java.Writer, p PositionMoveRotation) { p.encode(w) }

// DecodePositionMoveRotation reads a PositionMoveRotation.
func DecodePositionMoveRotation(r *java.Reader) PositionMoveRotation {
	return decodePositionMoveRotation(r)
}

func (p PositionMoveRotation) encode(w *java.Writer) {
	p.Pos.encode(w)
	p.Delta.encode(w)
	w.Float32(p.Yaw)
	w.Float32(p.Pitch)
}

func decodePositionMoveRotation(r *java.Reader) PositionMoveRotation {
	return PositionMoveRotation{
		Pos:   decodeVec3(r),
		Delta: decodeVec3(r),
		Yaw:   r.Float32(),
		Pitch: r.Float32(),
	}
}

// PositionAndRotation is a Vec3 position paired with yaw and pitch.
type PositionAndRotation struct {
	Pos   Vec3
	Yaw   float32
	Pitch float32
}

// EncodePositionAndRotation writes a PositionAndRotation.
func EncodePositionAndRotation(w *java.Writer, p PositionAndRotation) { p.encode(w) }

// DecodePositionAndRotation reads a PositionAndRotation.
func DecodePositionAndRotation(r *java.Reader) PositionAndRotation {
	return decodePositionAndRotation(r)
}

func (p PositionAndRotation) encode(w *java.Writer) {
	p.Pos.encode(w)
	w.Float32(p.Yaw)
	w.Float32(p.Pitch)
}

func decodePositionAndRotation(r *java.Reader) PositionAndRotation {
	return PositionAndRotation{
		Pos:   decodeVec3(r),
		Yaw:   r.Float32(),
		Pitch: r.Float32(),
	}
}

const (
	lpAbsMax = 1.7179869183e10
	lpAbsMin = 3.051944088384301e-5
)

func sanitizeLP(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v > lpAbsMax {
		return lpAbsMax
	}
	if v < -lpAbsMax {
		return -lpAbsMax
	}
	return v
}

func packLPComponent(norm float64) uint64 {
	return uint64(math.Round((norm*0.5 + 0.5) * 32766.0))
}

func unpackLPComponent(q uint64) float64 {
	v := min(float64(q&32767), 32766.0)
	return v*2.0/32766.0 - 1.0
}

// EncodeLpVec3 encodes v using Minecraft 26.3's LpVec3 (Vec3.LP_STREAM_CODEC).
func EncodeLpVec3(w *java.Writer, v Vec3) {
	x, y, z := sanitizeLP(v.X), sanitizeLP(v.Y), sanitizeLP(v.Z)
	maxAbs := max(math.Abs(x), max(math.Abs(y), math.Abs(z)))
	if maxAbs < lpAbsMin {
		w.Byte(0)
		return
	}
	scale := uint64(math.Ceil(maxAbs))
	hasCont := (scale & 3) != scale
	flags := scale & 3
	if hasCont {
		flags |= 4
	}
	s := float64(scale)
	packed := flags | (packLPComponent(x/s) << 3) | (packLPComponent(y/s) << 18) | (packLPComponent(z/s) << 33)
	w.Byte(byte(packed))
	w.Byte(byte(packed >> 8))
	w.Uint32(uint32(packed >> 16))
	if hasCont {
		w.VarInt(int32(scale >> 2))
	}
}

// DecodeLpVec3 decodes a 26.3 LpVec3 vector.
func DecodeLpVec3(r *java.Reader) Vec3 {
	b0 := r.Byte()
	if r.Err() != nil || b0 == 0 {
		return Vec3{}
	}
	b1 := r.Byte()
	hi := r.Uint32()
	packed := (uint64(hi) << 16) | (uint64(b1) << 8) | uint64(b0)
	scale := uint64(b0 & 3)
	if b0&4 != 0 {
		scale |= uint64(uint32(r.VarInt())) << 2
	}
	s := float64(scale)
	return Vec3{
		X: unpackLPComponent(packed>>3) * s,
		Y: unpackLPComponent(packed>>18) * s,
		Z: unpackLPComponent(packed>>33) * s,
	}
}

// VecDeltaStep is a single step of a stepped VecDelta movement.
type VecDeltaStep struct {
	Ticks      int32
	XA, YA, ZA int16
}

// VecDelta encodes entity relative position deltas (1/4096 block units).
// When len(Steps) == 0, Linear (XA, YA, ZA) is written; otherwise Stepped entries are written.
type VecDelta struct {
	XA, YA, ZA int16
	Steps      []VecDeltaStep
}

func (d VecDelta) encode(w *java.Writer, onGround bool) {
	props := int32(len(d.Steps)) << 1
	if onGround {
		props |= 1
	}
	w.VarInt(props)
	if len(d.Steps) == 0 {
		w.Int16(d.XA)
		w.Int16(d.YA)
		w.Int16(d.ZA)
		return
	}
	for _, st := range d.Steps {
		w.VarInt(st.Ticks)
		w.Int16(st.XA)
		w.Int16(st.YA)
		w.Int16(st.ZA)
	}
}

func decodeVecDelta(r *java.Reader) (VecDelta, bool) {
	props := r.VarInt()
	onGround := props&1 != 0
	steps := int(uint32(props) >> 1)
	if r.Err() != nil {
		return VecDelta{}, false
	}
	if steps == 0 {
		return VecDelta{XA: r.Int16(), YA: r.Int16(), ZA: r.Int16()}, onGround
	}
	if steps*7 > r.Len() {
		r.Failf("v777: vec delta steps %d exceed remaining bytes %d", steps, r.Len())
		return VecDelta{}, false
	}
	out := make([]VecDeltaStep, steps)
	for i := range out {
		out[i] = VecDeltaStep{Ticks: r.VarInt(), XA: r.Int16(), YA: r.Int16(), ZA: r.Int16()}
	}
	return VecDelta{Steps: out}, onGround
}

// ProfileProperty is a property entry of a GameProfile (such as "textures").
type ProfileProperty struct {
	Name      string
	Value     string
	Signature java.Optional[string]
}

// GameProfile identifies a Java Edition player and their signed properties.
type GameProfile struct {
	ID         [16]byte
	Name       string
	Properties []ProfileProperty
}

func encodeProfileProperties(w *java.Writer, props []ProfileProperty) {
	w.VarInt(int32(len(props)))
	for _, p := range props {
		w.String(p.Name)
		w.String(p.Value)
		java.WriteOptional(w, p.Signature, (*java.Writer).String)
	}
}

func decodeProfileProperties(r *java.Reader) []ProfileProperty {
	return java.ReadSlice(r, 16, func(r *java.Reader) ProfileProperty {
		return ProfileProperty{
			Name:      r.StringMax(64),
			Value:     r.String(),
			Signature: java.ReadOptional(r, (*java.Reader).String),
		}
	})
}

// EncodeGameProfile writes a GameProfile (UUID, Name, Properties).
func EncodeGameProfile(w *java.Writer, g GameProfile) { g.encode(w) }

// DecodeGameProfile reads a GameProfile.
func DecodeGameProfile(r *java.Reader) GameProfile { return decodeGameProfile(r) }

func (g GameProfile) encode(w *java.Writer) {
	w.UUID(g.ID)
	w.String(g.Name)
	encodeProfileProperties(w, g.Properties)
}

func decodeGameProfile(r *java.Reader) GameProfile {
	return GameProfile{
		ID:         r.UUID(),
		Name:       r.StringMax(16),
		Properties: decodeProfileProperties(r),
	}
}

// KnownPack identifies a resource/data pack negotiated during Configuration.
type KnownPack struct {
	Namespace string
	ID        string
	Version   string
}

func (k KnownPack) encode(w *java.Writer) {
	w.String(k.Namespace)
	w.String(k.ID)
	w.String(k.Version)
}

func decodeKnownPack(r *java.Reader) KnownPack {
	return KnownPack{
		Namespace: r.String(),
		ID:        r.String(),
		Version:   r.String(),
	}
}

// SoundEventHolder encodes Holder<SoundEvent> (0 = direct, >0 = registryId+1).
type SoundEventHolder struct {
	HasDirect bool
	ID        int32
	Location  string
	Range     java.Optional[float32]
}

// EncodeSoundEventHolder writes a Holder<SoundEvent>.
func EncodeSoundEventHolder(w *java.Writer, s SoundEventHolder) { s.encode(w) }

// DecodeSoundEventHolder reads a Holder<SoundEvent>.
func DecodeSoundEventHolder(r *java.Reader) SoundEventHolder { return decodeSoundEventHolder(r) }

func (s SoundEventHolder) encode(w *java.Writer) {
	if s.HasDirect {
		w.VarInt(0)
		w.String(s.Location)
		java.WriteOptional(w, s.Range, (*java.Writer).Float32)
		return
	}
	w.VarInt(s.ID + 1)
}

func decodeSoundEventHolder(r *java.Reader) SoundEventHolder {
	v := r.VarInt()
	if r.Err() != nil {
		return SoundEventHolder{}
	}
	if v == 0 {
		return SoundEventHolder{
			HasDirect: true,
			Location:  r.String(),
			Range:     java.ReadOptional(r, (*java.Reader).Float32),
		}
	}
	return SoundEventHolder{ID: v - 1}
}

// NumberFormat encodes scoreboard objective/score number formatting.
// Type: 0=blank, 1=styled (CompoundTag Style), 2=fixed (Component NBT).
type NumberFormat struct {
	Type  int32
	Value any
}

func (n NumberFormat) encode(w *java.Writer) {
	w.VarInt(n.Type)
	if n.Type == 1 || n.Type == 2 {
		_ = w.NetworkNBT(n.Value)
	}
}

func decodeNumberFormat(r *java.Reader) NumberFormat {
	t := r.VarInt()
	if r.Err() != nil || (t != 1 && t != 2) {
		return NumberFormat{Type: t}
	}
	return NumberFormat{Type: t, Value: r.NetworkNBT()}
}
