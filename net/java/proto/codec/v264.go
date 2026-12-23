package codec

import (
	"fmt"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
)

// Packet IDs added or replaced in Java Edition 26.4+ (protocols 778, 779).
const (
	// LoginS2CApplyOptions is Login S2C 0x06 (minecraft:apply_options).
	LoginS2CApplyOptions int32 = 0x06
	// LoginC2SOptionsApplied is Login C2S 0x05 (minecraft:options_applied).
	LoginC2SOptionsApplied int32 = 0x05

	// ConfigS2CCommands is Configuration S2C 0x15 (minecraft:commands).
	ConfigS2CCommands int32 = 0x15

	// PlayS2CAddEntityMotion is Play S2C 0x02 (minecraft:add_entity_motion).
	PlayS2CAddEntityMotion int32 = 0x02

	// LoginOptionEncryption enables X25519-derived AES-128-CFB8 encryption.
	LoginOptionEncryption uint8 = 0x01
	// LoginOptionCompression enables zlib compression after LoginAcknowledged.
	LoginOptionCompression uint8 = 0x02
)

// LoginKeyS2C264Packet is Java 26.4+ Login S2C 0x01 (minecraft:key).
type LoginKeyS2C264Packet struct {
	Salt               int64
	ServerID           string
	ServerKey          []byte
	ShouldAuthenticate bool
}

func (p *LoginKeyS2C264Packet) ID() int32 { return v777.LoginS2CHello }
func (p *LoginKeyS2C264Packet) Encode(w *java.Writer) {
	w.Int64(p.Salt)
	w.String(p.ServerID)
	w.ByteArray(p.ServerKey)
	w.Bool(p.ShouldAuthenticate)
}
func (p *LoginKeyS2C264Packet) Decode(r *java.Reader) {
	p.Salt = r.Int64()
	p.ServerID = r.StringMax(20)
	p.ServerKey = r.ByteArrayMax(256 + 128)
	p.ShouldAuthenticate = r.Bool()
}

// LoginKeyC2S264Packet is Java 26.4+ Login C2S 0x01 (minecraft:key).
type LoginKeyC2S264Packet struct {
	ClientKey []byte
	Signature [32]byte
}

func (p *LoginKeyC2S264Packet) ID() int32 { return v777.LoginC2SKey }
func (p *LoginKeyC2S264Packet) Encode(w *java.Writer) {
	w.ByteArray(p.ClientKey)
	w.Bytes(p.Signature[:])
}
func (p *LoginKeyC2S264Packet) Decode(r *java.Reader) {
	p.ClientKey = r.ByteArrayMax(256 + 128)
	copy(p.Signature[:], r.Next(32))
}

// LoginApplyOptionsPacket is Java 26.4+ Login S2C 0x06 (minecraft:apply_options).
type LoginApplyOptionsPacket struct {
	Options uint8
}

func (p *LoginApplyOptionsPacket) ID() int32             { return LoginS2CApplyOptions }
func (p *LoginApplyOptionsPacket) Encode(w *java.Writer) { w.Byte(p.Options) }
func (p *LoginApplyOptionsPacket) Decode(r *java.Reader) { p.Options = r.Byte() }

// LoginOptionsAppliedPacket is Java 26.4+ Login C2S 0x05 (minecraft:options_applied).
type LoginOptionsAppliedPacket struct{}

func (p *LoginOptionsAppliedPacket) ID() int32           { return LoginC2SOptionsApplied }
func (p *LoginOptionsAppliedPacket) Encode(*java.Writer) {}
func (p *LoginOptionsAppliedPacket) Decode(*java.Reader) {}

// LoginFinished264Packet is Java 26.4+ Login S2C 0x02 (minecraft:login_finished),
// adding the trailing connection-options bitmask byte after SessionID.
type LoginFinished264Packet struct {
	Profile   v777.GameProfile
	SessionID [16]byte
	Options   uint8
}

func (p *LoginFinished264Packet) ID() int32 { return v777.LoginS2CFinished }
func (p *LoginFinished264Packet) Encode(w *java.Writer) {
	v777.EncodeGameProfile(w, p.Profile)
	w.UUID(p.SessionID)
	w.Byte(p.Options)
}
func (p *LoginFinished264Packet) Decode(r *java.Reader) {
	p.Profile = v777.DecodeGameProfile(r)
	p.SessionID = r.UUID()
	p.Options = r.Byte()
}

// particleMap778 maps v778/v779 parameterized particle IDs back to v777
// canonical dispatch IDs.
var particleMap778 = map[int32]int32{
	1:   1,   // minecraft:block
	2:   2,   // minecraft:block_marker
	7:   7,   // minecraft:geyser
	8:   8,   // minecraft:geyser_base
	9:   9,   // minecraft:geyser_poof
	10:  10,  // minecraft:geyser_plume
	15:  15,  // minecraft:dragon_breath
	21:  21,  // minecraft:dust
	22:  22,  // minecraft:dust_color_transition
	23:  23,  // minecraft:effect
	28:  28,  // minecraft:entity_effect
	37:  36,  // minecraft:falling_dust
	47:  46,  // minecraft:tinted_leaves
	49:  48,  // minecraft:sculk_charge
	53:  52,  // minecraft:flash
	57:  56,  // minecraft:instant_effect
	58:  57,  // minecraft:item
	59:  58,  // minecraft:vibration
	60:  59,  // minecraft:trail
	115: 115, // minecraft:shriek
	121: 121, // minecraft:dust_pillar
	125: 125, // minecraft:block_crumble
}

func mapParticle778(id int32) int32 {
	return particleMap778[id]
}

// mapComponent778779 maps Java 26.4+ data_component_type IDs back to v777
// dispatch IDs (minecraft:dispense_behavior was inserted at index 45 in 26.4).
func mapComponent778779(id int32) int32 {
	switch {
	case id < 45:
		return id
	case id == 45:
		return -1
	default:
		return id - 1
	}
}

func wireID778779(state State, id int32) (int32, bool) {
	switch state {
	case StateLogin:
		return id, id >= 0 && id <= LoginS2CApplyOptions
	case StateConfig:
		return id, id >= 0 && id <= ConfigS2CCommands
	case StatePlay:
		switch {
		case id < 0 || id > v777.PlayS2CShowDialog:
			return 0, false
		case id < PlayS2CAddEntityMotion:
			return id, true
		default:
			// minecraft:add_entity_motion was inserted at Play S2C 0x02.
			return id + 1, true
		}
	default:
		return 0, false
	}
}

func encode778(w *java.Writer, state State, pk v777.Packet) (int32, bool, error) {
	return encode264(w, 778, state, pk)
}

func encode779(w *java.Writer, state State, pk v777.Packet) (int32, bool, error) {
	return encode264(w, 779, state, pk)
}

func encode264(w *java.Writer, proto int32, state State, pk v777.Packet) (int32, bool, error) {
	wireID, valid := wireID778779(state, pk.ID())
	if !valid {
		return 0, false, fmt.Errorf("codec: packet %T (id 0x%02X) invalid for state %d in v%d", pk, pk.ID(), state, proto)
	}
	switch state {
	case StateLogin:
		encode264Login(w, pk)
	case StateConfig:
		encode264Config(w, pk)
	case StatePlay:
		encode264Play(w, pk)
	}
	if err := w.Err(); err != nil {
		return 0, false, fmt.Errorf("codec: encode v%d %T: %w", proto, pk, err)
	}
	return wireID, true, nil
}

func encode264Login(w *java.Writer, pk v777.Packet) {
	if p, ok := pk.(*v777.LoginFinishedPacket); ok {
		(&LoginFinished264Packet{Profile: p.Profile, SessionID: p.SessionID}).Encode(w)
		return
	}
	pk.Encode(w)
}

func encode264Config(w *java.Writer, pk v777.Packet) {
	if p, ok := pk.(*v777.ConfigTransferPacket); ok {
		w.String(p.Host)
		w.VarInt(p.Port)
		w.VarInt(0) // empty properties map
		return
	}
	pk.Encode(w)
}

func encode264Play(w *java.Writer, pk v777.Packet) {
	switch p := pk.(type) {
	case *v777.PlayS2CLoginPacket:
		w.Int32(p.PlayerID)
		w.Bool(p.Hardcore)
		java.WriteSlice(w, p.Levels, (*java.Writer).String)
		w.VarInt(p.MaxPlayers)
		w.VarInt(p.ChunkRadius)
		w.VarInt(p.SimulationDistance)
		w.Bool(p.ReducedDebugInfo)
		w.Bool(p.ShowDeathScreen)
		w.Bool(p.DoLimitedCrafting)
		encode264SpawnInfo(w, p.CommonPlayerSpawnInfo)
		w.Bool(p.OnlineMode)
		w.Bool(p.EnforcesSecureChat)
	case *v777.PlayS2CRespawnPacket:
		encode264SpawnInfo(w, p.CommonPlayerSpawnInfo)
		w.Byte(p.DataToKeep)
	case *v777.PlayS2CExplodePacket:
		w.Float64(p.Center.X)
		w.Float64(p.Center.Y)
		w.Float64(p.Center.Z)
		w.Float32(p.Radius)
		w.Int32(p.BlockCount)
		// PlayerKnockback was removed in 26.4.
		v777.EncodeParticleOptionsWith(w, p.ExplosionParticle, mapParticle778, mapComponent778779)
		v777.EncodeSoundEventHolder(w, p.ExplosionSound)
		java.WriteSlice(w, p.BlockParticles, func(w *java.Writer, b v777.WeightedExplosionParticle) {
			v777.EncodeParticleOptionsWith(w, b.Particle, mapParticle778, mapComponent778779)
			w.Float32(b.Scaling)
			w.Float32(b.Speed)
			w.VarInt(b.Weight)
		})
	case *v777.PlayS2CTransferPacket:
		w.String(p.Host)
		w.VarInt(p.Port)
		w.VarInt(0) // empty properties map
	case *v777.PlayS2CCommandsPacket:
		encode264Commands(w, p)
	case *v777.PlayS2CLevelParticlesPacket:
		w.Bool(p.OverrideLimiter)
		w.Bool(p.AlwaysShow)
		w.Float64(p.X)
		w.Float64(p.Y)
		w.Float64(p.Z)
		w.Float32(p.XDist)
		w.Float32(p.YDist)
		w.Float32(p.ZDist)
		w.Float32(p.XMaxSpeed)
		w.Float32(p.YMaxSpeed)
		w.Float32(p.ZMaxSpeed)
		w.Int32(p.Count)
		w.VarInt(p.RandomizationType)
		v777.EncodeParticleOptionsWith(w, p.Particle, mapParticle778, mapComponent778779)
	case *v777.PlayS2CSetEntityDataPacket:
		w.VarInt(p.EntityID)
		for _, it := range p.Items {
			v777.EncodeEntityDataEntryWith(w, it, mapParticle778, mapComponent778779)
		}
		w.Byte(0xFF)
	case *v777.PlayS2CSetEquipmentPacket:
		w.VarInt(p.EntityID)
		for i, eq := range p.Slots {
			slot := eq.Slot & 0x7F
			if i+1 < len(p.Slots) {
				slot |= 0x80
			}
			w.Byte(slot)
			v777.EncodeItemStackWith(w, eq.Item, false, mapComponent778779)
		}
	case *v777.PlayS2CContainerSetContentPacket:
		w.VarInt(p.ContainerID)
		w.VarInt(p.StateID)
		java.WriteSlice(w, p.Items, func(w *java.Writer, it v777.ItemStack) {
			v777.EncodeItemStackWith(w, it, false, mapComponent778779)
		})
		v777.EncodeItemStackWith(w, p.CarriedItem, false, mapComponent778779)
	case *v777.PlayS2CContainerSetSlotPacket:
		w.VarInt(p.ContainerID)
		w.VarInt(p.StateID)
		w.Int16(p.Slot)
		v777.EncodeItemStackWith(w, p.Item, false, mapComponent778779)
	case *v777.PlayS2CSetCursorItemPacket:
		v777.EncodeItemStackWith(w, p.Contents, false, mapComponent778779)
	case *v777.PlayS2CSetPlayerInventoryPacket:
		w.VarInt(p.Slot)
		v777.EncodeItemStackWith(w, p.Contents, false, mapComponent778779)
	case *v777.PlayS2CMerchantOffersPacket:
		w.VarInt(p.ContainerID)
		java.WriteSlice(w, p.Offers, func(w *java.Writer, o v777.MerchantOffer) {
			v777.EncodeMerchantOfferWith(w, o, mapComponent778779)
		})
		w.VarInt(p.VillagerLevel)
		w.VarInt(p.VillagerXP)
		w.Bool(p.ShowProgress)
		w.Bool(p.CanRestock)
	default:
		pk.Encode(w)
	}
}

func encode264SpawnInfo(w *java.Writer, c v777.CommonPlayerSpawnInfo) {
	// Java 26.4 removed both HashedSeed and IsDebug from CommonPlayerSpawnInfo.
	w.VarInt(c.DimensionTypeID)
	w.String(c.Dimension)
	w.VarInt(c.GameType)
	v777.WriteOptionalVarInt(w, c.PreviousGameType)
	w.Bool(c.IsFlat)
	java.WriteOptional(w, c.LastDeathLocation, func(w *java.Writer, g v777.GlobalPos) {
		w.String(g.Dimension)
		w.Position(g.Pos)
	})
	w.VarInt(c.PortalCooldown)
	w.VarInt(c.SeaLevel)
}

func encode264Commands(w *java.Writer, p *v777.PlayS2CCommandsPacket) {
	java.WriteSlice(w, p.Entries, func(w *java.Writer, n v777.CommandNodeEntry) {
		w.Byte(n.Flags)
		java.WriteSlice(w, n.Children, (*java.Writer).VarInt)
		if n.Flags&v777.CmdFlagRedirect != 0 {
			w.VarInt(n.RedirectNode)
		}
		switch n.Flags & v777.CmdFlagTypeMask {
		case v777.CmdNodeLiteral:
			w.String(n.Name)
		case v777.CmdNodeArgument:
			w.String(n.Name)
			encode264CommandArgProps(w, n.Argument)
			if n.Flags&v777.CmdFlagCustomSuggestions != 0 {
				w.String(n.SuggestionsType)
			}
		}
	})
	w.VarInt(p.RootIndex)
}

// encode264CommandArgProps encodes a command_argument_type in Java 26.4+ ID space.
func encode264CommandArgProps(w *java.Writer, a v777.CommandArgumentProperties) {
	w.VarInt(a.ParserID)
	switch a.ParserID {
	case 15: // minecraft:float
		w.Byte(a.NumberFlag)
		if a.NumberFlag&1 != 0 {
			w.Float32(a.MinFloat)
		}
		if a.NumberFlag&2 != 0 {
			w.Float32(a.MaxFloat)
		}
	case 11: // minecraft:double
		w.Byte(a.NumberFlag)
		if a.NumberFlag&1 != 0 {
			w.Float64(a.MinDouble)
		}
		if a.NumberFlag&2 != 0 {
			w.Float64(a.MaxDouble)
		}
	case 24: // minecraft:integer
		w.Byte(a.NumberFlag)
		if a.NumberFlag&1 != 0 {
			w.Int32(a.MinInt)
		}
		if a.NumberFlag&2 != 0 {
			w.Int32(a.MaxInt)
		}
	case 29: // minecraft:long
		w.Byte(a.NumberFlag)
		if a.NumberFlag&1 != 0 {
			w.Int64(a.MinLong)
		}
		if a.NumberFlag&2 != 0 {
			w.Int64(a.MaxLong)
		}
	case 12, 48: // minecraft:entity, minecraft:score_holder
		w.Byte(a.EntityFlag)
	case 58: // minecraft:time
		w.Int32(a.MinInt)
	case 43, 45, 46: // minecraft:resource, minecraft:resource_or_tag, minecraft:resource_selector
		w.String(a.Registry)
	}
}

func decode778(state State, wireID int32, body []byte) (v777.Packet, error) {
	return decode264(778, state, wireID, body)
}

func decode779(state State, wireID int32, body []byte) (v777.Packet, error) {
	return decode264(779, state, wireID, body)
}

func decode264(proto int32, state State, wireID int32, body []byte) (v777.Packet, error) {
	r := java.NewReader(body)
	switch state {
	case StateLogin:
		switch wireID {
		case v777.LoginC2SKey:
			return decodeAndCheck(proto, &LoginKeyC2S264Packet{}, r)
		case LoginC2SOptionsApplied:
			return decodeAndCheck(proto, &LoginOptionsAppliedPacket{}, r)
		default:
			return decodeFromTable(proto, "login", wireID, loginC2SFactories, r)
		}
	case StateConfig:
		return decodeFromTable(proto, "config", wireID, configC2SFactories, r)
	case StatePlay:
		if wireID == v777.PlayC2SSetCreativeModeSlot {
			pk := &v777.PlayC2SSetCreativeModeSlotPacket{
				SlotNum: r.Int16(),
				Item:    v777.DecodeItemStackWith(r, true, mapComponent778779),
			}
			if err := finishReader(proto, r); err != nil {
				return nil, fmt.Errorf("decode v%d %T: %w", proto, pk, err)
			}
			return pk, nil
		}
		return decodePlayC2S(777, wireID, r)
	default:
		return nil, fmt.Errorf("codec: unknown protocol state %d", state)
	}
}
