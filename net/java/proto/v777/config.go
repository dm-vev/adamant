package v777

import "github.com/dm-vev/adamant/net/java"

// PackedRegistryEntry is an entry in ConfigS2CRegistryDataPacket.
type PackedRegistryEntry struct {
	ID   string
	Data java.Optional[any]
}

// TagEntry is a tag name mapped to numeric registry IDs.
type TagEntry struct {
	Name string
	IDs  []int32
}

// RegistryTags holds all network tags for one registry.
type RegistryTags struct {
	Registry string
	Tags     []TagEntry
}

// ReportDetail is a key-value entry in CustomReportDetails.
type ReportDetail struct {
	Title       string
	Description string
}

// ServerLink is an entry in ServerLinks.
// When CustomLabel.Set is false, KnownType encodes the built-in KnownLinkType ordinal.
type ServerLink struct {
	KnownType   int32
	CustomLabel java.Optional[any]
	URL         string
}

func encodeTagRegistries(w *java.Writer, regs []RegistryTags) {
	w.VarInt(int32(len(regs)))
	for _, reg := range regs {
		w.String(reg.Registry)
		w.VarInt(int32(len(reg.Tags)))
		for _, tag := range reg.Tags {
			w.String(tag.Name)
			java.WriteSlice(w, tag.IDs, (*java.Writer).VarInt)
		}
	}
}

func decodeTagRegistries(r *java.Reader) []RegistryTags {
	return java.ReadSlice(r, 4096, func(r *java.Reader) RegistryTags {
		reg := r.String()
		tags := java.ReadSlice(r, 65536, func(r *java.Reader) TagEntry {
			name := r.String()
			ids := java.ReadSlice(r, 65536, (*java.Reader).VarInt)
			return TagEntry{Name: name, IDs: ids}
		})
		return RegistryTags{Registry: reg, Tags: tags}
	})
}

// ConfigCookieRequestPacket is Config S2C 0x00.
type ConfigCookieRequestPacket struct{ Key string }

func (p *ConfigCookieRequestPacket) ID() int32             { return ConfigS2CCookieRequest }
func (p *ConfigCookieRequestPacket) Encode(w *java.Writer) { w.String(p.Key) }
func (p *ConfigCookieRequestPacket) Decode(r *java.Reader) { p.Key = r.String() }

// ConfigCustomPayloadS2CPacket is Config S2C 0x01.
type ConfigCustomPayloadS2CPacket struct {
	Channel string
	Data    []byte
}

func (p *ConfigCustomPayloadS2CPacket) ID() int32 { return ConfigS2CCustomPayload }
func (p *ConfigCustomPayloadS2CPacket) Encode(w *java.Writer) {
	w.String(p.Channel)
	w.Bytes(p.Data)
}
func (p *ConfigCustomPayloadS2CPacket) Decode(r *java.Reader) {
	p.Channel = r.String()
	p.Data = r.Bytes()
}

// ConfigDisconnectPacket is Config S2C 0x02 (Reason is NetworkNBT).
type ConfigDisconnectPacket struct{ Reason any }

func (p *ConfigDisconnectPacket) ID() int32             { return ConfigS2CDisconnect }
func (p *ConfigDisconnectPacket) Encode(w *java.Writer) { _ = w.NetworkNBT(p.Reason) }
func (p *ConfigDisconnectPacket) Decode(r *java.Reader) { p.Reason = r.NetworkNBT() }

// ConfigFinishPacket is Config S2C 0x03.
type ConfigFinishPacket struct{}

func (p *ConfigFinishPacket) ID() int32           { return ConfigS2CFinishConfiguration }
func (p *ConfigFinishPacket) Encode(*java.Writer) {}
func (p *ConfigFinishPacket) Decode(*java.Reader) {}

// ConfigKeepAliveS2CPacket is Config S2C 0x04.
type ConfigKeepAliveS2CPacket struct{ KeepAliveID int64 }

func (p *ConfigKeepAliveS2CPacket) ID() int32             { return ConfigS2CKeepAlive }
func (p *ConfigKeepAliveS2CPacket) Encode(w *java.Writer) { w.Int64(p.KeepAliveID) }
func (p *ConfigKeepAliveS2CPacket) Decode(r *java.Reader) { p.KeepAliveID = r.Int64() }

// ConfigPingPacket is Config S2C 0x05.
type ConfigPingPacket struct{ PingID int32 }

func (p *ConfigPingPacket) ID() int32             { return ConfigS2CPing }
func (p *ConfigPingPacket) Encode(w *java.Writer) { w.Int32(p.PingID) }
func (p *ConfigPingPacket) Decode(r *java.Reader) { p.PingID = r.Int32() }

// ConfigResetChatPacket is Config S2C 0x06.
type ConfigResetChatPacket struct{}

func (p *ConfigResetChatPacket) ID() int32           { return ConfigS2CResetChat }
func (p *ConfigResetChatPacket) Encode(*java.Writer) {}
func (p *ConfigResetChatPacket) Decode(*java.Reader) {}

// ConfigRegistryDataPacket is Config S2C 0x07.
type ConfigRegistryDataPacket struct {
	Registry string
	Entries  []PackedRegistryEntry
}

func (p *ConfigRegistryDataPacket) ID() int32 { return ConfigS2CRegistryData }
func (p *ConfigRegistryDataPacket) Encode(w *java.Writer) {
	w.String(p.Registry)
	w.VarInt(int32(len(p.Entries)))
	for _, e := range p.Entries {
		w.String(e.ID)
		java.WriteOptional(w, e.Data, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
	}
}
func (p *ConfigRegistryDataPacket) Decode(r *java.Reader) {
	p.Registry = r.String()
	p.Entries = java.ReadSlice(r, 65536, func(r *java.Reader) PackedRegistryEntry {
		return PackedRegistryEntry{
			ID:   r.String(),
			Data: java.ReadOptional(r, (*java.Reader).NetworkNBT),
		}
	})
}

// ConfigResourcePackPopPacket is Config S2C 0x08.
type ConfigResourcePackPopPacket struct{ PackID java.Optional[[16]byte] }

func (p *ConfigResourcePackPopPacket) ID() int32 { return ConfigS2CResourcePackPop }
func (p *ConfigResourcePackPopPacket) Encode(w *java.Writer) {
	java.WriteOptional(w, p.PackID, (*java.Writer).UUID)
}
func (p *ConfigResourcePackPopPacket) Decode(r *java.Reader) {
	p.PackID = java.ReadOptional(r, (*java.Reader).UUID)
}

// ConfigResourcePackPushPacket is Config S2C 0x09.
type ConfigResourcePackPushPacket struct {
	PackID   [16]byte
	URL      string
	Hash     string
	Required bool
	Prompt   java.Optional[any]
}

func (p *ConfigResourcePackPushPacket) ID() int32 { return ConfigS2CResourcePackPush }
func (p *ConfigResourcePackPushPacket) Encode(w *java.Writer) {
	w.UUID(p.PackID)
	w.String(p.URL)
	w.String(p.Hash)
	w.Bool(p.Required)
	java.WriteOptional(w, p.Prompt, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
}
func (p *ConfigResourcePackPushPacket) Decode(r *java.Reader) {
	p.PackID = r.UUID()
	p.URL = r.String()
	p.Hash = r.StringMax(40)
	p.Required = r.Bool()
	p.Prompt = java.ReadOptional(r, (*java.Reader).NetworkNBT)
}

// ConfigPostEffectsPacket is Config S2C 0x0A.
type ConfigPostEffectsPacket struct{ Effects []string }

func (p *ConfigPostEffectsPacket) ID() int32 { return ConfigS2CPostEffects }
func (p *ConfigPostEffectsPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Effects, (*java.Writer).String)
}
func (p *ConfigPostEffectsPacket) Decode(r *java.Reader) {
	p.Effects = java.ReadSlice(r, 1024, (*java.Reader).String)
}

// ConfigStoreCookiePacket is Config S2C 0x0B.
type ConfigStoreCookiePacket struct {
	Key     string
	Payload []byte
}

func (p *ConfigStoreCookiePacket) ID() int32 { return ConfigS2CStoreCookie }
func (p *ConfigStoreCookiePacket) Encode(w *java.Writer) {
	w.String(p.Key)
	w.ByteArray(p.Payload)
}
func (p *ConfigStoreCookiePacket) Decode(r *java.Reader) {
	p.Key = r.String()
	p.Payload = r.ByteArrayMax(5120)
}

// ConfigTransferPacket is Config S2C 0x0C.
type ConfigTransferPacket struct {
	Host string
	Port int32
}

func (p *ConfigTransferPacket) ID() int32 { return ConfigS2CTransfer }
func (p *ConfigTransferPacket) Encode(w *java.Writer) {
	w.String(p.Host)
	w.VarInt(p.Port)
}
func (p *ConfigTransferPacket) Decode(r *java.Reader) {
	p.Host = r.String()
	p.Port = r.VarInt()
}

// ConfigUpdateEnabledFeaturesPacket is Config S2C 0x0D.
type ConfigUpdateEnabledFeaturesPacket struct{ Features []string }

func (p *ConfigUpdateEnabledFeaturesPacket) ID() int32 { return ConfigS2CUpdateEnabledFeatures }
func (p *ConfigUpdateEnabledFeaturesPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Features, (*java.Writer).String)
}
func (p *ConfigUpdateEnabledFeaturesPacket) Decode(r *java.Reader) {
	p.Features = java.ReadSlice(r, 1024, (*java.Reader).String)
}

// ConfigUpdateTagsPacket is Config S2C 0x0E.
type ConfigUpdateTagsPacket struct{ Registries []RegistryTags }

func (p *ConfigUpdateTagsPacket) ID() int32             { return ConfigS2CUpdateTags }
func (p *ConfigUpdateTagsPacket) Encode(w *java.Writer) { encodeTagRegistries(w, p.Registries) }
func (p *ConfigUpdateTagsPacket) Decode(r *java.Reader) { p.Registries = decodeTagRegistries(r) }

// ConfigSelectKnownPacksS2CPacket is Config S2C 0x0F.
type ConfigSelectKnownPacksS2CPacket struct{ Packs []KnownPack }

func (p *ConfigSelectKnownPacksS2CPacket) ID() int32 { return ConfigS2CSelectKnownPacks }
func (p *ConfigSelectKnownPacksS2CPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Packs, func(w *java.Writer, kp KnownPack) { kp.encode(w) })
}
func (p *ConfigSelectKnownPacksS2CPacket) Decode(r *java.Reader) {
	p.Packs = java.ReadSlice(r, 1024, decodeKnownPack)
}

// ConfigCustomReportDetailsPacket is Config S2C 0x10.
type ConfigCustomReportDetailsPacket struct{ Details []ReportDetail }

func (p *ConfigCustomReportDetailsPacket) ID() int32 { return ConfigS2CCustomReportDetails }
func (p *ConfigCustomReportDetailsPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Details, func(w *java.Writer, d ReportDetail) {
		w.String(d.Title)
		w.String(d.Description)
	})
}
func (p *ConfigCustomReportDetailsPacket) Decode(r *java.Reader) {
	p.Details = java.ReadSlice(r, 32, func(r *java.Reader) ReportDetail {
		return ReportDetail{Title: r.StringMax(128), Description: r.StringMax(4096)}
	})
}

// ConfigServerLinksPacket is Config S2C 0x11.
type ConfigServerLinksPacket struct{ Links []ServerLink }

func (p *ConfigServerLinksPacket) ID() int32             { return ConfigS2CServerLinks }
func (p *ConfigServerLinksPacket) Encode(w *java.Writer) { encodeServerLinks(w, p.Links) }
func (p *ConfigServerLinksPacket) Decode(r *java.Reader) { p.Links = decodeServerLinks(r) }

func encodeServerLinks(w *java.Writer, links []ServerLink) {
	java.WriteSlice(w, links, func(w *java.Writer, l ServerLink) {
		w.Bool(!l.CustomLabel.Set)
		if !l.CustomLabel.Set {
			w.VarInt(l.KnownType)
		} else {
			_ = w.NetworkNBT(l.CustomLabel.Val)
		}
		w.String(l.URL)
	})
}

func decodeServerLinks(r *java.Reader) []ServerLink {
	return java.ReadSlice(r, 1024, func(r *java.Reader) ServerLink {
		isKnown := r.Bool()
		var link ServerLink
		if isKnown {
			link.KnownType = r.VarInt()
		} else {
			link.CustomLabel = java.Some(r.NetworkNBT())
		}
		link.URL = r.String()
		return link
	})
}

// ConfigClearDialogPacket is Config S2C 0x12.
type ConfigClearDialogPacket struct{}

func (p *ConfigClearDialogPacket) ID() int32           { return ConfigS2CClearDialog }
func (p *ConfigClearDialogPacket) Encode(*java.Writer) {}
func (p *ConfigClearDialogPacket) Decode(*java.Reader) {}

// ConfigShowDialogPacket is Config S2C 0x13 (CONTEXT_FREE_STREAM_CODEC: NetworkNBT).
type ConfigShowDialogPacket struct{ Dialog any }

func (p *ConfigShowDialogPacket) ID() int32             { return ConfigS2CShowDialog }
func (p *ConfigShowDialogPacket) Encode(w *java.Writer) { _ = w.NetworkNBT(p.Dialog) }
func (p *ConfigShowDialogPacket) Decode(r *java.Reader) { p.Dialog = r.NetworkNBT() }

// ConfigCodeOfConductPacket is Config S2C 0x14.
type ConfigCodeOfConductPacket struct{ CodeOfConduct string }

func (p *ConfigCodeOfConductPacket) ID() int32             { return ConfigS2CCodeOfConduct }
func (p *ConfigCodeOfConductPacket) Encode(w *java.Writer) { w.String(p.CodeOfConduct) }
func (p *ConfigCodeOfConductPacket) Decode(r *java.Reader) { p.CodeOfConduct = r.String() }

// ConfigClientInformationPacket is Config C2S 0x00 (and shared with Play C2S 0x0E).
type ConfigClientInformationPacket struct {
	Language             string
	ViewDistance         uint8
	ChatVisibility       int32
	ChatColors           bool
	ModelCustomisation   uint8
	MainHand             int32
	TextFilteringEnabled bool
	AllowsListing        bool
	ParticleStatus       int32
}

func (p *ConfigClientInformationPacket) ID() int32             { return ConfigC2SClientInformation }
func (p *ConfigClientInformationPacket) Encode(w *java.Writer) { p.encodeFields(w) }
func (p *ConfigClientInformationPacket) Decode(r *java.Reader) { p.decodeFields(r) }

func (p *ConfigClientInformationPacket) encodeFields(w *java.Writer) {
	w.String(p.Language)
	w.Byte(p.ViewDistance)
	w.VarInt(p.ChatVisibility)
	w.Bool(p.ChatColors)
	w.Byte(p.ModelCustomisation)
	w.VarInt(p.MainHand)
	w.Bool(p.TextFilteringEnabled)
	w.Bool(p.AllowsListing)
	w.VarInt(p.ParticleStatus)
}

func (p *ConfigClientInformationPacket) decodeFields(r *java.Reader) {
	p.Language = r.StringMax(16)
	p.ViewDistance = r.Byte()
	p.ChatVisibility = r.VarInt()
	p.ChatColors = r.Bool()
	p.ModelCustomisation = r.Byte()
	p.MainHand = r.VarInt()
	p.TextFilteringEnabled = r.Bool()
	p.AllowsListing = r.Bool()
	p.ParticleStatus = r.VarInt()
}

// ConfigCookieResponsePacket is Config C2S 0x01.
type ConfigCookieResponsePacket struct {
	Key     string
	Payload java.Optional[[]byte]
}

func (p *ConfigCookieResponsePacket) ID() int32 { return ConfigC2SCookieResponse }
func (p *ConfigCookieResponsePacket) Encode(w *java.Writer) {
	w.String(p.Key)
	java.WriteOptional(w, p.Payload, (*java.Writer).ByteArray)
}
func (p *ConfigCookieResponsePacket) Decode(r *java.Reader) {
	p.Key = r.String()
	p.Payload = java.ReadOptional(r, func(r *java.Reader) []byte { return r.ByteArrayMax(5120) })
}

// ConfigCustomPayloadC2SPacket is Config C2S 0x02.
type ConfigCustomPayloadC2SPacket struct {
	Channel string
	Data    []byte
}

func (p *ConfigCustomPayloadC2SPacket) ID() int32 { return ConfigC2SCustomPayload }
func (p *ConfigCustomPayloadC2SPacket) Encode(w *java.Writer) {
	w.String(p.Channel)
	w.Bytes(p.Data)
}
func (p *ConfigCustomPayloadC2SPacket) Decode(r *java.Reader) {
	p.Channel = r.String()
	if r.Len() > 32767 {
		r.Failf("v777: custom payload length %d exceeds 32767", r.Len())
		return
	}
	p.Data = r.Bytes()
}

// ConfigFinishAckPacket is Config C2S 0x03.
type ConfigFinishAckPacket struct{}

func (p *ConfigFinishAckPacket) ID() int32           { return ConfigC2SFinishConfiguration }
func (p *ConfigFinishAckPacket) Encode(*java.Writer) {}
func (p *ConfigFinishAckPacket) Decode(*java.Reader) {}

// ConfigKeepAliveC2SPacket is Config C2S 0x04.
type ConfigKeepAliveC2SPacket struct{ KeepAliveID int64 }

func (p *ConfigKeepAliveC2SPacket) ID() int32             { return ConfigC2SKeepAlive }
func (p *ConfigKeepAliveC2SPacket) Encode(w *java.Writer) { w.Int64(p.KeepAliveID) }
func (p *ConfigKeepAliveC2SPacket) Decode(r *java.Reader) { p.KeepAliveID = r.Int64() }

// ConfigPongPacket is Config C2S 0x05.
type ConfigPongPacket struct{ PongID int32 }

func (p *ConfigPongPacket) ID() int32             { return ConfigC2SPong }
func (p *ConfigPongPacket) Encode(w *java.Writer) { w.Int32(p.PongID) }
func (p *ConfigPongPacket) Decode(r *java.Reader) { p.PongID = r.Int32() }

// ConfigResourcePackPacket is Config C2S 0x06.
type ConfigResourcePackPacket struct {
	PackID [16]byte
	Action int32
}

func (p *ConfigResourcePackPacket) ID() int32 { return ConfigC2SResourcePack }
func (p *ConfigResourcePackPacket) Encode(w *java.Writer) {
	w.UUID(p.PackID)
	w.VarInt(p.Action)
}
func (p *ConfigResourcePackPacket) Decode(r *java.Reader) {
	p.PackID = r.UUID()
	p.Action = r.VarInt()
}

// ConfigSelectKnownPacksC2SPacket is Config C2S 0x07.
type ConfigSelectKnownPacksC2SPacket struct{ Packs []KnownPack }

func (p *ConfigSelectKnownPacksC2SPacket) ID() int32 { return ConfigC2SSelectKnownPacks }
func (p *ConfigSelectKnownPacksC2SPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Packs, func(w *java.Writer, kp KnownPack) { kp.encode(w) })
}
func (p *ConfigSelectKnownPacksC2SPacket) Decode(r *java.Reader) {
	p.Packs = java.ReadSlice(r, 1024, decodeKnownPack)
}

// ConfigCustomClickActionPacket is Config C2S 0x08.
type ConfigCustomClickActionPacket struct {
	ActionID string
	Payload  java.Optional[any]
}

func (p *ConfigCustomClickActionPacket) ID() int32 { return ConfigC2SCustomClickAction }
func (p *ConfigCustomClickActionPacket) Encode(w *java.Writer) {
	encodeCustomClickAction(w, p.ActionID, p.Payload)
}
func (p *ConfigCustomClickActionPacket) Decode(r *java.Reader) {
	p.ActionID, p.Payload = decodeCustomClickAction(r)
}

func encodeCustomClickAction(w *java.Writer, actionID string, payload java.Optional[any]) {
	w.String(actionID)
	var sub java.Writer
	if payload.Set {
		_ = sub.NetworkNBT(payload.Val)
	} else {
		_ = sub.NetworkNBT(nil)
	}
	w.ByteArray(sub.B)
}

func decodeCustomClickAction(r *java.Reader) (string, java.Optional[any]) {
	id := r.String()
	raw := r.ByteArrayMax(65536)
	if r.Err() != nil {
		return "", java.Optional[any]{}
	}
	sr := java.NewReader(raw)
	val := sr.NetworkNBT()
	if err := sr.Err(); err != nil {
		r.Fail(err)
		return "", java.Optional[any]{}
	}
	if sr.Len() != 0 {
		r.Failf("v777: %d trailing bytes in custom click action payload", sr.Len())
		return "", java.Optional[any]{}
	}
	if val == nil {
		return id, java.None[any]()
	}
	return id, java.Some(val)
}

// ConfigAcceptCodeOfConductPacket is Config C2S 0x09.
type ConfigAcceptCodeOfConductPacket struct{}

func (p *ConfigAcceptCodeOfConductPacket) ID() int32           { return ConfigC2SAcceptCodeOfConduct }
func (p *ConfigAcceptCodeOfConductPacket) Encode(*java.Writer) {}
func (p *ConfigAcceptCodeOfConductPacket) Decode(*java.Reader) {}
