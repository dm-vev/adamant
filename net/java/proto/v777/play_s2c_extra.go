package v777

import (
	"fmt"

	"github.com/dm-vev/adamant/net/java"
)

// PlayS2CContainerSetContentPacket is Play S2C 0x12.
type PlayS2CContainerSetContentPacket struct {
	ContainerID int32
	StateID     int32
	Items       []ItemStack
	CarriedItem ItemStack
}

func (p *PlayS2CContainerSetContentPacket) ID() int32 { return PlayS2CContainerSetContent }
func (p *PlayS2CContainerSetContentPacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	w.VarInt(p.StateID)
	java.WriteSlice(w, p.Items, func(w *java.Writer, it ItemStack) { it.encode(w, false) })
	p.CarriedItem.encode(w, false)
}
func (p *PlayS2CContainerSetContentPacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.StateID = r.VarInt()
	p.Items = java.ReadSlice(r, 4096, func(r *java.Reader) ItemStack {
		return decodeItemStack(r, false)
	})
	p.CarriedItem = decodeItemStack(r, false)
}

// PlayS2CContainerSetSlotPacket is Play S2C 0x14.
type PlayS2CContainerSetSlotPacket struct {
	ContainerID int32
	StateID     int32
	Slot        int16
	Item        ItemStack
}

func (p *PlayS2CContainerSetSlotPacket) ID() int32 { return PlayS2CContainerSetSlot }
func (p *PlayS2CContainerSetSlotPacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	w.VarInt(p.StateID)
	w.Int16(p.Slot)
	p.Item.encode(w, false)
}
func (p *PlayS2CContainerSetSlotPacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.StateID = r.VarInt()
	p.Slot = r.Int16()
	p.Item = decodeItemStack(r, false)
}

// PlayS2CSetCursorItemPacket is Play S2C 0x62.
type PlayS2CSetCursorItemPacket struct{ Contents ItemStack }

func (p *PlayS2CSetCursorItemPacket) ID() int32             { return PlayS2CSetCursorItem }
func (p *PlayS2CSetCursorItemPacket) Encode(w *java.Writer) { p.Contents.encode(w, false) }
func (p *PlayS2CSetCursorItemPacket) Decode(r *java.Reader) { p.Contents = decodeItemStack(r, false) }

// PlayS2CSetPlayerInventoryPacket is Play S2C 0x6E.
type PlayS2CSetPlayerInventoryPacket struct {
	Slot     int32
	Contents ItemStack
}

func (p *PlayS2CSetPlayerInventoryPacket) ID() int32 { return PlayS2CSetPlayerInventory }
func (p *PlayS2CSetPlayerInventoryPacket) Encode(w *java.Writer) {
	w.VarInt(p.Slot)
	p.Contents.encode(w, false)
}
func (p *PlayS2CSetPlayerInventoryPacket) Decode(r *java.Reader) {
	p.Slot = r.VarInt()
	p.Contents = decodeItemStack(r, false)
}

// PlayS2COpenScreenPacket is Play S2C 0x3C.
type PlayS2COpenScreenPacket struct {
	ContainerID int32
	MenuTypeID  int32
	Title       any
}

func (p *PlayS2COpenScreenPacket) ID() int32 { return PlayS2COpenScreen }
func (p *PlayS2COpenScreenPacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	w.VarInt(p.MenuTypeID)
	_ = w.NetworkNBT(p.Title)
}
func (p *PlayS2COpenScreenPacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.MenuTypeID = r.VarInt()
	p.Title = r.NetworkNBT()
}

// PlayS2CMountScreenOpenPacket is Play S2C 0x2A.
type PlayS2CMountScreenOpenPacket struct {
	ContainerID      int32
	InventoryColumns int32
	EntityID         int32
}

func (p *PlayS2CMountScreenOpenPacket) ID() int32 { return PlayS2CMountScreenOpen }
func (p *PlayS2CMountScreenOpenPacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	w.VarInt(p.InventoryColumns)
	w.Int32(p.EntityID)
}
func (p *PlayS2CMountScreenOpenPacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.InventoryColumns = r.VarInt()
	p.EntityID = r.Int32()
}

// PlayS2CContainerClosePacket is Play S2C 0x11.
type PlayS2CContainerClosePacket struct{ ContainerID int32 }

func (p *PlayS2CContainerClosePacket) ID() int32             { return PlayS2CContainerClose }
func (p *PlayS2CContainerClosePacket) Encode(w *java.Writer) { w.VarInt(p.ContainerID) }
func (p *PlayS2CContainerClosePacket) Decode(r *java.Reader) { p.ContainerID = r.VarInt() }

// PlayS2CContainerSetDataPacket is Play S2C 0x13.
type PlayS2CContainerSetDataPacket struct {
	ContainerID int32
	IDField     int16
	Value       int16
}

func (p *PlayS2CContainerSetDataPacket) ID() int32 { return PlayS2CContainerSetData }
func (p *PlayS2CContainerSetDataPacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	w.Int16(p.IDField)
	w.Int16(p.Value)
}
func (p *PlayS2CContainerSetDataPacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.IDField = r.Int16()
	p.Value = r.Int16()
}

// PlayS2CMerchantOffersPacket is Play S2C 0x35.
type PlayS2CMerchantOffersPacket struct {
	ContainerID   int32
	Offers        []MerchantOffer
	VillagerLevel int32
	VillagerXP    int32
	ShowProgress  bool
	CanRestock    bool
}

func (p *PlayS2CMerchantOffersPacket) ID() int32 { return PlayS2CMerchantOffers }
func (p *PlayS2CMerchantOffersPacket) Encode(w *java.Writer) {
	w.VarInt(p.ContainerID)
	java.WriteSlice(w, p.Offers, func(w *java.Writer, o MerchantOffer) { o.encode(w) })
	w.VarInt(p.VillagerLevel)
	w.VarInt(p.VillagerXP)
	w.Bool(p.ShowProgress)
	w.Bool(p.CanRestock)
}
func (p *PlayS2CMerchantOffersPacket) Decode(r *java.Reader) {
	p.ContainerID = r.VarInt()
	p.Offers = java.ReadSlice(r, 256, decodeMerchantOffer)
	p.VillagerLevel = r.VarInt()
	p.VillagerXP = r.VarInt()
	p.ShowProgress = r.Bool()
	p.CanRestock = r.Bool()
}

// PlayS2COpenBookPacket is Play S2C 0x3B.
type PlayS2COpenBookPacket struct{ Hand int32 }

func (p *PlayS2COpenBookPacket) ID() int32             { return PlayS2COpenBook }
func (p *PlayS2COpenBookPacket) Encode(w *java.Writer) { w.VarInt(p.Hand) }
func (p *PlayS2COpenBookPacket) Decode(r *java.Reader) { p.Hand = r.VarInt() }

// PlayS2COpenSignEditorPacket is Play S2C 0x3D (uses SignTextSlot VarInt in 26.3).
type PlayS2COpenSignEditorPacket struct {
	Pos         java.Position
	IsFrontText bool
}

func (p *PlayS2COpenSignEditorPacket) ID() int32 { return PlayS2COpenSignEditor }
func (p *PlayS2COpenSignEditorPacket) Encode(w *java.Writer) {
	w.Position(p.Pos)
	if p.IsFrontText {
		w.VarInt(SignSlotFront)
		return
	}
	w.VarInt(SignSlotBack)
}
func (p *PlayS2COpenSignEditorPacket) Decode(r *java.Reader) {
	p.Pos = r.Position()
	p.IsFrontText = r.VarInt() != SignSlotBack
}

// PlayS2CCooldownPacket is Play S2C 0x16.
type PlayS2CCooldownPacket struct {
	CooldownGroup string
	Duration      int32
}

func (p *PlayS2CCooldownPacket) ID() int32 { return PlayS2CCooldown }
func (p *PlayS2CCooldownPacket) Encode(w *java.Writer) {
	w.String(p.CooldownGroup)
	w.VarInt(p.Duration)
}
func (p *PlayS2CCooldownPacket) Decode(r *java.Reader) {
	p.CooldownGroup = r.String()
	p.Duration = r.VarInt()
}

// Command node flags for PlayS2CCommands (0x10).
const (
	CmdFlagTypeMask          uint8 = 0x03
	CmdNodeRoot              uint8 = 0x00
	CmdNodeLiteral           uint8 = 0x01
	CmdNodeArgument          uint8 = 0x02
	CmdFlagExecutable        uint8 = 0x04
	CmdFlagRedirect          uint8 = 0x08
	CmdFlagCustomSuggestions uint8 = 0x10
	CmdFlagRestricted        uint8 = 0x20
)

// CommandArgumentProperties holds optional per-parser metadata in CommandNodeEntry.
type CommandArgumentProperties struct {
	ParserID   int32
	NumberFlag uint8
	MinFloat   float32
	MaxFloat   float32
	MinDouble  float64
	MaxDouble  float64
	MinInt     int32
	MaxInt     int32
	MinLong    int64
	MaxLong    int64
	StringMode int32
	EntityFlag uint8
	Registry   string
}

func (a CommandArgumentProperties) encode(w *java.Writer) {
	w.VarInt(a.ParserID)
	switch a.ParserID {
	case 1:
		w.Byte(a.NumberFlag)
		if a.NumberFlag&1 != 0 {
			w.Float32(a.MinFloat)
		}
		if a.NumberFlag&2 != 0 {
			w.Float32(a.MaxFloat)
		}
	case 2:
		w.Byte(a.NumberFlag)
		if a.NumberFlag&1 != 0 {
			w.Float64(a.MinDouble)
		}
		if a.NumberFlag&2 != 0 {
			w.Float64(a.MaxDouble)
		}
	case 3:
		w.Byte(a.NumberFlag)
		if a.NumberFlag&1 != 0 {
			w.Int32(a.MinInt)
		}
		if a.NumberFlag&2 != 0 {
			w.Int32(a.MaxInt)
		}
	case 4:
		w.Byte(a.NumberFlag)
		if a.NumberFlag&1 != 0 {
			w.Int64(a.MinLong)
		}
		if a.NumberFlag&2 != 0 {
			w.Int64(a.MaxLong)
		}
	case 5:
		w.VarInt(a.StringMode)
	case 6, 31:
		w.Byte(a.EntityFlag)
	case 43:
		w.Int32(a.MinInt)
	case 44, 45, 46, 47, 48:
		w.String(a.Registry)
	}
}

func decodeCommandArgumentProperties(r *java.Reader) CommandArgumentProperties {
	a := CommandArgumentProperties{ParserID: r.VarInt()}
	switch a.ParserID {
	case 1:
		a.NumberFlag = r.Byte()
		if a.NumberFlag&1 != 0 {
			a.MinFloat = r.Float32()
		}
		if a.NumberFlag&2 != 0 {
			a.MaxFloat = r.Float32()
		}
	case 2:
		a.NumberFlag = r.Byte()
		if a.NumberFlag&1 != 0 {
			a.MinDouble = r.Float64()
		}
		if a.NumberFlag&2 != 0 {
			a.MaxDouble = r.Float64()
		}
	case 3:
		a.NumberFlag = r.Byte()
		if a.NumberFlag&1 != 0 {
			a.MinInt = r.Int32()
		}
		if a.NumberFlag&2 != 0 {
			a.MaxInt = r.Int32()
		}
	case 4:
		a.NumberFlag = r.Byte()
		if a.NumberFlag&1 != 0 {
			a.MinLong = r.Int64()
		}
		if a.NumberFlag&2 != 0 {
			a.MaxLong = r.Int64()
		}
	case 5:
		a.StringMode = r.VarInt()
	case 6, 31:
		a.EntityFlag = r.Byte()
	case 43:
		a.MinInt = r.Int32()
	case 44, 45, 46, 47, 48:
		a.Registry = r.String()
	}
	return a
}

// CommandNodeEntry encodes one Brigadier node inside PlayS2CCommands (0x10).
type CommandNodeEntry struct {
	Flags           uint8
	Children        []int32
	RedirectNode    int32
	Name            string
	Argument        CommandArgumentProperties
	SuggestionsType string
}

func (n CommandNodeEntry) encode(w *java.Writer) {
	w.Byte(n.Flags)
	java.WriteSlice(w, n.Children, (*java.Writer).VarInt)
	if n.Flags&CmdFlagRedirect != 0 {
		w.VarInt(n.RedirectNode)
	}
	switch n.Flags & CmdFlagTypeMask {
	case CmdNodeLiteral:
		w.String(n.Name)
	case CmdNodeArgument:
		w.String(n.Name)
		n.Argument.encode(w)
		if n.Flags&CmdFlagCustomSuggestions != 0 {
			w.String(n.SuggestionsType)
		}
	}
}

func decodeCommandNodeEntry(r *java.Reader) CommandNodeEntry {
	n := CommandNodeEntry{
		Flags:    r.Byte(),
		Children: java.ReadSlice(r, 4096, (*java.Reader).VarInt),
	}
	if n.Flags&CmdFlagRedirect != 0 {
		n.RedirectNode = r.VarInt()
	}
	switch n.Flags & CmdFlagTypeMask {
	case CmdNodeLiteral:
		n.Name = r.String()
	case CmdNodeArgument:
		n.Name = r.String()
		n.Argument = decodeCommandArgumentProperties(r)
		if n.Flags&CmdFlagCustomSuggestions != 0 {
			n.SuggestionsType = r.String()
		}
	}
	return n
}

// PlayS2CCommandsPacket is Play S2C 0x10.
type PlayS2CCommandsPacket struct {
	Entries   []CommandNodeEntry
	RootIndex int32
}

func (p *PlayS2CCommandsPacket) ID() int32 { return PlayS2CCommands }
func (p *PlayS2CCommandsPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Entries, func(w *java.Writer, n CommandNodeEntry) { n.encode(w) })
	w.VarInt(p.RootIndex)
}
func (p *PlayS2CCommandsPacket) Decode(r *java.Reader) {
	p.Entries = java.ReadSlice(r, 65536, decodeCommandNodeEntry)
	p.RootIndex = r.VarInt()
}

// CommandSuggestionEntry is one candidate in PlayS2CCommandSuggestions (0x0F).
type CommandSuggestionEntry struct {
	Text    string
	Tooltip java.Optional[any]
}

// PlayS2CCommandSuggestionsPacket is Play S2C 0x0F.
type PlayS2CCommandSuggestionsPacket struct {
	RequestID   int32
	Start       int32
	Length      int32
	Suggestions []CommandSuggestionEntry
}

func (p *PlayS2CCommandSuggestionsPacket) ID() int32 { return PlayS2CCommandSuggestions }
func (p *PlayS2CCommandSuggestionsPacket) Encode(w *java.Writer) {
	w.VarInt(p.RequestID)
	w.VarInt(p.Start)
	w.VarInt(p.Length)
	java.WriteSlice(w, p.Suggestions, func(w *java.Writer, s CommandSuggestionEntry) {
		w.String(s.Text)
		java.WriteOptional(w, s.Tooltip, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
	})
}
func (p *PlayS2CCommandSuggestionsPacket) Decode(r *java.Reader) {
	p.RequestID = r.VarInt()
	p.Start = r.VarInt()
	p.Length = r.VarInt()
	p.Suggestions = java.ReadSlice(r, 4096, func(r *java.Reader) CommandSuggestionEntry {
		return CommandSuggestionEntry{
			Text:    r.String(),
			Tooltip: java.ReadOptional(r, (*java.Reader).NetworkNBT),
		}
	})
}

// ChatTypeBound encodes ChatType.Bound.STREAM_CODEC (Holder<ChatType> + name + optional targetName).
type ChatTypeBound struct {
	HasDirect        bool
	ChatTypeID       int32
	DirectChat       string
	DirectChatParams []int32
	DirectChatStyle  any
	DirectNarration  string
	DirectNarrParams []int32
	DirectNarrStyle  any
	Name             any
	TargetName       java.Optional[any]
}

func (c ChatTypeBound) encode(w *java.Writer) {
	if c.HasDirect {
		w.VarInt(0)
		encodeChatTypeDecoration(w, c.DirectChat, c.DirectChatParams, c.DirectChatStyle)
		encodeChatTypeDecoration(w, c.DirectNarration, c.DirectNarrParams, c.DirectNarrStyle)
	} else {
		w.VarInt(c.ChatTypeID + 1)
	}
	_ = w.NetworkNBT(c.Name)
	java.WriteOptional(w, c.TargetName, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
}

func encodeChatTypeDecoration(w *java.Writer, key string, params []int32, style any) {
	w.String(key)
	java.WriteSlice(w, params, (*java.Writer).VarInt)
	_ = w.NetworkNBT(style)
}

func decodeChatTypeDecoration(r *java.Reader) (string, []int32, any) {
	return r.String(), java.ReadSlice(r, 16, (*java.Reader).VarInt), r.NetworkNBT()
}

func decodeChatTypeBound(r *java.Reader) ChatTypeBound {
	var out ChatTypeBound
	v := r.VarInt()
	if r.Err() != nil {
		return out
	}
	if v == 0 {
		out.HasDirect = true
		out.DirectChat, out.DirectChatParams, out.DirectChatStyle = decodeChatTypeDecoration(r)
		out.DirectNarration, out.DirectNarrParams, out.DirectNarrStyle = decodeChatTypeDecoration(r)
	} else {
		out.ChatTypeID = v - 1
	}
	out.Name = r.NetworkNBT()
	out.TargetName = java.ReadOptional(r, (*java.Reader).NetworkNBT)
	return out
}

// PlayS2CSystemChatPacket is Play S2C 0x7C.
type PlayS2CSystemChatPacket struct {
	Content any
	Overlay bool
}

func (p *PlayS2CSystemChatPacket) ID() int32 { return PlayS2CSystemChat }
func (p *PlayS2CSystemChatPacket) Encode(w *java.Writer) {
	_ = w.NetworkNBT(p.Content)
	w.Bool(p.Overlay)
}
func (p *PlayS2CSystemChatPacket) Decode(r *java.Reader) {
	p.Content = r.NetworkNBT()
	p.Overlay = r.Bool()
}

// PlayS2CDisguisedChatPacket is Play S2C 0x21.
type PlayS2CDisguisedChatPacket struct {
	Message  any
	ChatType ChatTypeBound
}

func (p *PlayS2CDisguisedChatPacket) ID() int32 { return PlayS2CDisguisedChat }
func (p *PlayS2CDisguisedChatPacket) Encode(w *java.Writer) {
	_ = w.NetworkNBT(p.Message)
	p.ChatType.encode(w)
}
func (p *PlayS2CDisguisedChatPacket) Decode(r *java.Reader) {
	p.Message = r.NetworkNBT()
	p.ChatType = decodeChatTypeBound(r)
}

// FilterMask encodes net.minecraft.network.chat.FilterMask (0=PASS_THROUGH, 1=FULLY_FILTERED, 2=PARTIALLY_FILTERED).
type FilterMask struct {
	Type int32
	Mask []int64
}

// EncodeWith writes f using ByteBitSet when byteBitSet is true (26.3+),
// or FriendlyByteBuf.writeBitSet when false (26.1–26.2).
func (f FilterMask) EncodeWith(w *java.Writer, byteBitSet bool) {
	w.VarInt(f.Type)
	if f.Type == 2 {
		if byteBitSet {
			w.ByteBitSet(f.Mask)
		} else {
			w.BitSet(f.Mask)
		}
	}
}

func (f FilterMask) encode(w *java.Writer) { f.EncodeWith(w, true) }

func decodeFilterMaskWith(r *java.Reader, byteBitSet bool) FilterMask {
	t := r.VarInt()
	if t == 2 {
		var mask []int64
		if byteBitSet {
			mask = r.ByteBitSet()
		} else {
			mask = r.BitSet()
		}
		return FilterMask{Type: t, Mask: mask}
	}
	return FilterMask{Type: t}
}

// MessageSignaturePacked encodes MessageSignature.Packed (0 = inline 256-byte signature, else ID+1).
type MessageSignaturePacked struct {
	ID        int32
	Signature []byte
}

func (m MessageSignaturePacked) encode(w *java.Writer) {
	w.VarInt(m.ID + 1)
	if m.ID == -1 {
		if len(m.Signature) != 256 {
			w.Fail(fmt.Errorf("v777: inline message signature length %d != 256", len(m.Signature)))
			return
		}
		w.Bytes(m.Signature)
	}
}

func decodeMessageSignaturePacked(r *java.Reader) MessageSignaturePacked {
	v := r.VarInt() - 1
	if v == -1 && r.Err() == nil {
		return MessageSignaturePacked{ID: -1, Signature: r.Next(256)}
	}
	return MessageSignaturePacked{ID: v}
}

// PlayS2CPlayerChatPacket is Play S2C 0x42.
type PlayS2CPlayerChatPacket struct {
	GlobalIndex     int32
	Sender          [16]byte
	Index           int32
	Signature       java.Optional[[]byte] // 256-byte raw signature if present
	BodyContent     string
	BodyTimestamp   int64
	BodySalt        int64
	LastSeen        []MessageSignaturePacked
	UnsignedContent java.Optional[any]
	FilterMask      FilterMask
	ChatType        ChatTypeBound
}

func (p *PlayS2CPlayerChatPacket) ID() int32             { return PlayS2CPlayerChat }
func (p *PlayS2CPlayerChatPacket) Encode(w *java.Writer) { p.EncodeWith(w, true) }

// EncodeWith writes p using ByteBitSet for FilterMask when byteBitSet is true (26.3+),
// or FriendlyByteBuf.writeBitSet when false (26.1–26.2).
func (p *PlayS2CPlayerChatPacket) EncodeWith(w *java.Writer, byteBitSet bool) {
	w.VarInt(p.GlobalIndex)
	w.UUID(p.Sender)
	w.VarInt(p.Index)
	java.WriteOptional(w, p.Signature, func(w *java.Writer, sig []byte) {
		if len(sig) != 256 {
			w.Fail(fmt.Errorf("v777: message signature length %d != 256", len(sig)))
			return
		}
		w.Bytes(sig)
	})
	w.String(p.BodyContent)
	w.Int64(p.BodyTimestamp)
	w.Int64(p.BodySalt)
	java.WriteSlice(w, p.LastSeen, func(w *java.Writer, m MessageSignaturePacked) { m.encode(w) })
	java.WriteOptional(w, p.UnsignedContent, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
	p.FilterMask.EncodeWith(w, byteBitSet)
	p.ChatType.encode(w)
}
func (p *PlayS2CPlayerChatPacket) Decode(r *java.Reader) { p.DecodeWith(r, true) }

// DecodeWith reads p using ByteBitSet for FilterMask when byteBitSet is true (26.3+),
// or FriendlyByteBuf.readBitSet when false (26.1–26.2).
func (p *PlayS2CPlayerChatPacket) DecodeWith(r *java.Reader, byteBitSet bool) {
	p.GlobalIndex = r.VarInt()
	p.Sender = r.UUID()
	p.Index = r.VarInt()
	p.Signature = java.ReadOptional(r, func(r *java.Reader) []byte { return r.Next(256) })
	p.BodyContent = r.StringMax(256)
	p.BodyTimestamp = r.Int64()
	p.BodySalt = r.Int64()
	p.LastSeen = java.ReadSlice(r, 20, decodeMessageSignaturePacked)
	p.UnsignedContent = java.ReadOptional(r, (*java.Reader).NetworkNBT)
	p.FilterMask = decodeFilterMaskWith(r, byteBitSet)
	p.ChatType = decodeChatTypeBound(r)
}

// PlayS2CDeleteChatPacket is Play S2C 0x1F.
type PlayS2CDeleteChatPacket struct {
	Signature MessageSignaturePacked
}

func (p *PlayS2CDeleteChatPacket) ID() int32             { return PlayS2CDeleteChat }
func (p *PlayS2CDeleteChatPacket) Encode(w *java.Writer) { p.Signature.encode(w) }
func (p *PlayS2CDeleteChatPacket) Decode(r *java.Reader) {
	p.Signature = decodeMessageSignaturePacked(r)
}

// PlayS2CCustomChatCompletionsPacket is Play S2C 0x17.
type PlayS2CCustomChatCompletionsPacket struct {
	Action  int32
	Entries []string
}

func (p *PlayS2CCustomChatCompletionsPacket) ID() int32 { return PlayS2CCustomChatCompletions }
func (p *PlayS2CCustomChatCompletionsPacket) Encode(w *java.Writer) {
	w.VarInt(p.Action)
	java.WriteSlice(w, p.Entries, (*java.Writer).String)
}
func (p *PlayS2CCustomChatCompletionsPacket) Decode(r *java.Reader) {
	p.Action = r.VarInt()
	p.Entries = java.ReadSlice(r, 4096, (*java.Reader).String)
}

// BossBar operations for PlayS2CBossEvent (0x09).
const (
	BossOpAdd              int32 = 0
	BossOpRemove           int32 = 1
	BossOpUpdateProgress   int32 = 2
	BossOpUpdateName       int32 = 3
	BossOpUpdateStyle      int32 = 4
	BossOpUpdateProperties int32 = 5
)

// PlayS2CBossEventPacket is Play S2C 0x09.
type PlayS2CBossEventPacket struct {
	UUID     [16]byte
	Op       int32
	Name     any
	Progress float32
	Color    int32
	Overlay  int32
	Flags    uint8
}

func (p *PlayS2CBossEventPacket) ID() int32 { return PlayS2CBossEvent }
func (p *PlayS2CBossEventPacket) Encode(w *java.Writer) {
	w.UUID(p.UUID)
	w.VarInt(p.Op)
	switch p.Op {
	case BossOpAdd:
		_ = w.NetworkNBT(p.Name)
		w.Float32(p.Progress)
		w.VarInt(p.Color)
		w.VarInt(p.Overlay)
		w.Byte(p.Flags)
	case BossOpUpdateProgress:
		w.Float32(p.Progress)
	case BossOpUpdateName:
		_ = w.NetworkNBT(p.Name)
	case BossOpUpdateStyle:
		w.VarInt(p.Color)
		w.VarInt(p.Overlay)
	case BossOpUpdateProperties:
		w.Byte(p.Flags)
	}
}
func (p *PlayS2CBossEventPacket) Decode(r *java.Reader) {
	p.UUID = r.UUID()
	p.Op = r.VarInt()
	switch p.Op {
	case BossOpAdd:
		p.Name = r.NetworkNBT()
		p.Progress = r.Float32()
		p.Color = r.VarInt()
		p.Overlay = r.VarInt()
		p.Flags = r.Byte()
	case BossOpUpdateProgress:
		p.Progress = r.Float32()
	case BossOpUpdateName:
		p.Name = r.NetworkNBT()
	case BossOpUpdateStyle:
		p.Color = r.VarInt()
		p.Overlay = r.VarInt()
	case BossOpUpdateProperties:
		p.Flags = r.Byte()
	}
}

// PlayS2CSetObjectivePacket is Play S2C 0x6C (Method: 0=ADD, 1=REMOVE, 2=CHANGE).
type PlayS2CSetObjectivePacket struct {
	ObjectiveName string
	Method        int8
	DisplayName   any
	RenderType    int32
	NumberFormat  java.Optional[NumberFormat]
}

func (p *PlayS2CSetObjectivePacket) ID() int32 { return PlayS2CSetObjective }
func (p *PlayS2CSetObjectivePacket) Encode(w *java.Writer) {
	w.String(p.ObjectiveName)
	w.Int8(p.Method)
	if p.Method == 0 || p.Method == 2 {
		_ = w.NetworkNBT(p.DisplayName)
		w.VarInt(p.RenderType)
		java.WriteOptional(w, p.NumberFormat, func(w *java.Writer, nf NumberFormat) { nf.encode(w) })
	}
}
func (p *PlayS2CSetObjectivePacket) Decode(r *java.Reader) {
	p.ObjectiveName = r.String()
	p.Method = r.Int8()
	if p.Method == 0 || p.Method == 2 {
		p.DisplayName = r.NetworkNBT()
		p.RenderType = r.VarInt()
		p.NumberFormat = java.ReadOptional(r, decodeNumberFormat)
	}
}

// PlayS2CSetDisplayObjectivePacket is Play S2C 0x64.
type PlayS2CSetDisplayObjectivePacket struct {
	Slot          int32
	ObjectiveName string
}

func (p *PlayS2CSetDisplayObjectivePacket) ID() int32 { return PlayS2CSetDisplayObjective }
func (p *PlayS2CSetDisplayObjectivePacket) Encode(w *java.Writer) {
	w.VarInt(p.Slot)
	w.String(p.ObjectiveName)
}
func (p *PlayS2CSetDisplayObjectivePacket) Decode(r *java.Reader) {
	p.Slot = r.VarInt()
	p.ObjectiveName = r.String()
}

// PlayS2CSetScorePacket is Play S2C 0x70.
type PlayS2CSetScorePacket struct {
	Owner         string
	ObjectiveName string
	Score         int32
	Display       java.Optional[any]
	NumberFormat  java.Optional[NumberFormat]
}

func (p *PlayS2CSetScorePacket) ID() int32 { return PlayS2CSetScore }
func (p *PlayS2CSetScorePacket) Encode(w *java.Writer) {
	w.String(p.Owner)
	w.String(p.ObjectiveName)
	w.VarInt(p.Score)
	java.WriteOptional(w, p.Display, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
	java.WriteOptional(w, p.NumberFormat, func(w *java.Writer, nf NumberFormat) { nf.encode(w) })
}
func (p *PlayS2CSetScorePacket) Decode(r *java.Reader) {
	p.Owner = r.String()
	p.ObjectiveName = r.String()
	p.Score = r.VarInt()
	p.Display = java.ReadOptional(r, (*java.Reader).NetworkNBT)
	p.NumberFormat = java.ReadOptional(r, decodeNumberFormat)
}

// PlayS2CResetScorePacket is Play S2C 0x50.
type PlayS2CResetScorePacket struct {
	Owner         string
	ObjectiveName java.Optional[string]
}

func (p *PlayS2CResetScorePacket) ID() int32 { return PlayS2CResetScore }
func (p *PlayS2CResetScorePacket) Encode(w *java.Writer) {
	w.String(p.Owner)
	java.WriteOptional(w, p.ObjectiveName, (*java.Writer).String)
}
func (p *PlayS2CResetScorePacket) Decode(r *java.Reader) {
	p.Owner = r.String()
	p.ObjectiveName = java.ReadOptional(r, (*java.Reader).String)
}

// TeamParameters encodes ClientboundSetPlayerTeamPacket.Parameters.
type TeamParameters struct {
	DisplayName       any
	PlayerPrefix      any
	PlayerSuffix      any
	NameTagVisibility int32
	CollisionRule     int32
	Color             int32
	Options           uint8
}

func (t TeamParameters) encode(w *java.Writer) {
	_ = w.NetworkNBT(t.DisplayName)
	_ = w.NetworkNBT(t.PlayerPrefix)
	_ = w.NetworkNBT(t.PlayerSuffix)
	w.VarInt(t.NameTagVisibility)
	w.VarInt(t.CollisionRule)
	if t.Color >= 0 && t.Color <= 15 {
		w.Bool(true)
		w.VarInt(t.Color)
	} else {
		w.Bool(false)
	}
	w.Byte(t.Options)
}

func decodeTeamParameters(r *java.Reader) TeamParameters {
	p := TeamParameters{
		DisplayName:       r.NetworkNBT(),
		PlayerPrefix:      r.NetworkNBT(),
		PlayerSuffix:      r.NetworkNBT(),
		NameTagVisibility: r.VarInt(),
		CollisionRule:     r.VarInt(),
	}
	if r.Bool() {
		p.Color = r.VarInt()
	} else {
		p.Color = -1
	}
	p.Options = r.Byte()
	return p
}

// PlayS2CSetPlayerTeamPacket is Play S2C 0x6F.
// Method: 0=ADD, 1=REMOVE, 2=CHANGE, 3=JOIN, 4=LEAVE.
type PlayS2CSetPlayerTeamPacket struct {
	Name       string
	Method     int8
	Parameters java.Optional[TeamParameters]
	Players    []string
}

func (p *PlayS2CSetPlayerTeamPacket) ID() int32 { return PlayS2CSetPlayerTeam }
func (p *PlayS2CSetPlayerTeamPacket) Encode(w *java.Writer) {
	w.String(p.Name)
	w.Int8(p.Method)
	if p.Method == 0 || p.Method == 2 {
		p.Parameters.Val.encode(w)
	}
	if p.Method == 0 || p.Method == 3 || p.Method == 4 {
		java.WriteSlice(w, p.Players, (*java.Writer).String)
	}
}
func (p *PlayS2CSetPlayerTeamPacket) Decode(r *java.Reader) {
	p.Name = r.String()
	p.Method = r.Int8()
	if p.Method == 0 || p.Method == 2 {
		p.Parameters = java.Some(decodeTeamParameters(r))
	}
	if p.Method == 0 || p.Method == 3 || p.Method == 4 {
		p.Players = java.ReadSlice(r, 4096, (*java.Reader).String)
	}
}

// PlayS2CSoundPacket is Play S2C 0x77.
type PlayS2CSoundPacket struct {
	Sound  SoundEventHolder
	Source int32
	X      int32
	Y      int32
	Z      int32
	Volume float32
	Pitch  float32
	Seed   int64
}

func (p *PlayS2CSoundPacket) ID() int32 { return PlayS2CSound }
func (p *PlayS2CSoundPacket) Encode(w *java.Writer) {
	p.Sound.encode(w)
	w.VarInt(p.Source)
	w.Int32(p.X)
	w.Int32(p.Y)
	w.Int32(p.Z)
	w.Float32(p.Volume)
	w.Float32(p.Pitch)
	w.Int64(p.Seed)
}
func (p *PlayS2CSoundPacket) Decode(r *java.Reader) {
	p.Sound = decodeSoundEventHolder(r)
	p.Source = r.VarInt()
	p.X = r.Int32()
	p.Y = r.Int32()
	p.Z = r.Int32()
	p.Volume = r.Float32()
	p.Pitch = r.Float32()
	p.Seed = r.Int64()
}

// PlayS2CSoundEntityPacket is Play S2C 0x76.
type PlayS2CSoundEntityPacket struct {
	Sound    SoundEventHolder
	Source   int32
	EntityID int32
	Volume   float32
	Pitch    float32
	Seed     int64
}

func (p *PlayS2CSoundEntityPacket) ID() int32 { return PlayS2CSoundEntity }
func (p *PlayS2CSoundEntityPacket) Encode(w *java.Writer) {
	p.Sound.encode(w)
	w.VarInt(p.Source)
	w.VarInt(p.EntityID)
	w.Float32(p.Volume)
	w.Float32(p.Pitch)
	w.Int64(p.Seed)
}
func (p *PlayS2CSoundEntityPacket) Decode(r *java.Reader) {
	p.Sound = decodeSoundEventHolder(r)
	p.Source = r.VarInt()
	p.EntityID = r.VarInt()
	p.Volume = r.Float32()
	p.Pitch = r.Float32()
	p.Seed = r.Int64()
}

// PlayS2CStopSoundPacket is Play S2C 0x79.
type PlayS2CStopSoundPacket struct {
	Source java.Optional[int32]
	Name   java.Optional[string]
}

func (p *PlayS2CStopSoundPacket) ID() int32 { return PlayS2CStopSound }
func (p *PlayS2CStopSoundPacket) Encode(w *java.Writer) {
	var flags uint8
	if p.Source.Set {
		flags |= 1
	}
	if p.Name.Set {
		flags |= 2
	}
	w.Byte(flags)
	if p.Source.Set {
		w.VarInt(p.Source.Val)
	}
	if p.Name.Set {
		w.String(p.Name.Val)
	}
}
func (p *PlayS2CStopSoundPacket) Decode(r *java.Reader) {
	flags := r.Byte()
	if flags&1 != 0 {
		p.Source = java.Some(r.VarInt())
	} else {
		p.Source = java.None[int32]()
	}
	if flags&2 != 0 {
		p.Name = java.Some(r.String())
	} else {
		p.Name = java.None[string]()
	}
}

// PlayS2CLevelParticlesPacket is Play S2C 0x30 (26.3 directional MaxSpeed + RandomizationType).
type PlayS2CLevelParticlesPacket struct {
	Particle            ParticleOptions
	OverrideLimiter     bool
	AlwaysShow          bool
	X, Y, Z             float64
	XDist, YDist, ZDist float32
	XMaxSpeed           float32
	YMaxSpeed           float32
	ZMaxSpeed           float32
	Count               int32
	RandomizationType   int32
}

func (p *PlayS2CLevelParticlesPacket) ID() int32 { return PlayS2CLevelParticles }
func (p *PlayS2CLevelParticlesPacket) Encode(w *java.Writer) {
	p.Particle.encode(w)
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
	w.VarInt(p.Count)
	w.VarInt(p.RandomizationType)
}
func (p *PlayS2CLevelParticlesPacket) Decode(r *java.Reader) {
	p.Particle = decodeParticleOptions(r)
	p.OverrideLimiter = r.Bool()
	p.AlwaysShow = r.Bool()
	p.X, p.Y, p.Z = r.Float64(), r.Float64(), r.Float64()
	p.XDist, p.YDist, p.ZDist = r.Float32(), r.Float32(), r.Float32()
	p.XMaxSpeed, p.YMaxSpeed, p.ZMaxSpeed = r.Float32(), r.Float32(), r.Float32()
	p.Count = r.VarInt()
	p.RandomizationType = r.VarInt()
}

// WeightedExplosionParticle is one weighted particle entry in PlayS2CExplode (0x24).
type WeightedExplosionParticle struct {
	Particle ParticleOptions
	Scaling  float32
	Speed    float32
	Weight   int32
}

// PlayS2CExplodePacket is Play S2C 0x24 (verified 26.3 fields).
type PlayS2CExplodePacket struct {
	Center            Vec3
	Radius            float32
	BlockCount        int32
	PlayerKnockback   java.Optional[Vec3]
	ExplosionParticle ParticleOptions
	ExplosionSound    SoundEventHolder
	BlockParticles    []WeightedExplosionParticle
	PlaySound         bool
}

func (p *PlayS2CExplodePacket) ID() int32 { return PlayS2CExplode }
func (p *PlayS2CExplodePacket) Encode(w *java.Writer) {
	p.Center.encode(w)
	w.Float32(p.Radius)
	w.Int32(p.BlockCount)
	java.WriteOptional(w, p.PlayerKnockback, func(w *java.Writer, v Vec3) { v.encode(w) })
	p.ExplosionParticle.encode(w)
	p.ExplosionSound.encode(w)
	java.WriteSlice(w, p.BlockParticles, func(w *java.Writer, b WeightedExplosionParticle) {
		b.Particle.encode(w)
		w.Float32(b.Scaling)
		w.Float32(b.Speed)
		w.VarInt(b.Weight)
	})
	w.Bool(p.PlaySound)
}
func (p *PlayS2CExplodePacket) Decode(r *java.Reader) {
	p.Center = decodeVec3(r)
	p.Radius = r.Float32()
	p.BlockCount = r.Int32()
	p.PlayerKnockback = java.ReadOptional(r, decodeVec3)
	p.ExplosionParticle = decodeParticleOptions(r)
	p.ExplosionSound = decodeSoundEventHolder(r)
	p.BlockParticles = java.ReadSlice(r, 256, func(r *java.Reader) WeightedExplosionParticle {
		return WeightedExplosionParticle{
			Particle: decodeParticleOptions(r),
			Scaling:  r.Float32(),
			Speed:    r.Float32(),
			Weight:   r.VarInt(),
		}
	})
	p.PlaySound = r.Bool()
}

// PlayS2CGameEventPacket is Play S2C 0x27.
type PlayS2CGameEventPacket struct {
	Event uint8
	Param float32
}

func (p *PlayS2CGameEventPacket) ID() int32 { return PlayS2CGameEvent }
func (p *PlayS2CGameEventPacket) Encode(w *java.Writer) {
	w.Byte(p.Event)
	w.Float32(p.Param)
}
func (p *PlayS2CGameEventPacket) Decode(r *java.Reader) {
	p.Event = r.Byte()
	p.Param = r.Float32()
}

// PlayS2CSetTitleTextPacket is Play S2C 0x74.
type PlayS2CSetTitleTextPacket struct{ Text any }

func (p *PlayS2CSetTitleTextPacket) ID() int32             { return PlayS2CSetTitleText }
func (p *PlayS2CSetTitleTextPacket) Encode(w *java.Writer) { _ = w.NetworkNBT(p.Text) }
func (p *PlayS2CSetTitleTextPacket) Decode(r *java.Reader) { p.Text = r.NetworkNBT() }

// PlayS2CSetSubtitleTextPacket is Play S2C 0x72.
type PlayS2CSetSubtitleTextPacket struct{ Text any }

func (p *PlayS2CSetSubtitleTextPacket) ID() int32             { return PlayS2CSetSubtitleText }
func (p *PlayS2CSetSubtitleTextPacket) Encode(w *java.Writer) { _ = w.NetworkNBT(p.Text) }
func (p *PlayS2CSetSubtitleTextPacket) Decode(r *java.Reader) { p.Text = r.NetworkNBT() }

// PlayS2CSetActionBarTextPacket is Play S2C 0x59.
type PlayS2CSetActionBarTextPacket struct{ Text any }

func (p *PlayS2CSetActionBarTextPacket) ID() int32             { return PlayS2CSetActionBarText }
func (p *PlayS2CSetActionBarTextPacket) Encode(w *java.Writer) { _ = w.NetworkNBT(p.Text) }
func (p *PlayS2CSetActionBarTextPacket) Decode(r *java.Reader) { p.Text = r.NetworkNBT() }

// PlayS2CSetTitlesAnimationPacket is Play S2C 0x75.
type PlayS2CSetTitlesAnimationPacket struct {
	FadeIn  int32
	Stay    int32
	FadeOut int32
}

func (p *PlayS2CSetTitlesAnimationPacket) ID() int32 { return PlayS2CSetTitlesAnimation }
func (p *PlayS2CSetTitlesAnimationPacket) Encode(w *java.Writer) {
	w.Int32(p.FadeIn)
	w.Int32(p.Stay)
	w.Int32(p.FadeOut)
}
func (p *PlayS2CSetTitlesAnimationPacket) Decode(r *java.Reader) {
	p.FadeIn = r.Int32()
	p.Stay = r.Int32()
	p.FadeOut = r.Int32()
}

// PlayS2CClearTitlesPacket is Play S2C 0x0E.
type PlayS2CClearTitlesPacket struct{ ResetTimes bool }

func (p *PlayS2CClearTitlesPacket) ID() int32             { return PlayS2CClearTitles }
func (p *PlayS2CClearTitlesPacket) Encode(w *java.Writer) { w.Bool(p.ResetTimes) }
func (p *PlayS2CClearTitlesPacket) Decode(r *java.Reader) { p.ResetTimes = r.Bool() }

// PlayS2CTabListPacket is Play S2C 0x7D.
type PlayS2CTabListPacket struct {
	Header any
	Footer any
}

func (p *PlayS2CTabListPacket) ID() int32 { return PlayS2CTabList }
func (p *PlayS2CTabListPacket) Encode(w *java.Writer) {
	_ = w.NetworkNBT(p.Header)
	_ = w.NetworkNBT(p.Footer)
}
func (p *PlayS2CTabListPacket) Decode(r *java.Reader) {
	p.Header = r.NetworkNBT()
	p.Footer = r.NetworkNBT()
}

// MapDecoration is a single icon inside PlayS2CMapItemData (0x34).
type MapDecoration struct {
	Type int32
	X    int8
	Y    int8
	Rot  int8
	Name java.Optional[any]
}

// MapPatch is a dirty pixel rectangle inside PlayS2CMapItemData (0x34).
type MapPatch struct {
	Width     uint8
	Height    uint8
	StartX    uint8
	StartY    uint8
	MapColors []byte
}

// PlayS2CMapItemDataPacket is Play S2C 0x34.
type PlayS2CMapItemDataPacket struct {
	MapID       int32
	Scale       int8
	Locked      bool
	Decorations java.Optional[[]MapDecoration]
	ColorPatch  MapPatch
}

func (p *PlayS2CMapItemDataPacket) ID() int32 { return PlayS2CMapItemData }
func (p *PlayS2CMapItemDataPacket) Encode(w *java.Writer) {
	w.VarInt(p.MapID)
	w.Int8(p.Scale)
	w.Bool(p.Locked)
	java.WriteOptional(w, p.Decorations, func(w *java.Writer, decos []MapDecoration) {
		java.WriteSlice(w, decos, func(w *java.Writer, d MapDecoration) {
			w.VarInt(d.Type)
			w.Int8(d.X)
			w.Int8(d.Y)
			w.Int8(d.Rot)
			java.WriteOptional(w, d.Name, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
		})
	})
	w.Byte(p.ColorPatch.Width)
	if p.ColorPatch.Width > 0 {
		w.Byte(p.ColorPatch.Height)
		w.Byte(p.ColorPatch.StartX)
		w.Byte(p.ColorPatch.StartY)
		w.ByteArray(p.ColorPatch.MapColors)
	}
}
func (p *PlayS2CMapItemDataPacket) Decode(r *java.Reader) {
	p.MapID = r.VarInt()
	p.Scale = r.Int8()
	p.Locked = r.Bool()
	p.Decorations = java.ReadOptional(r, func(r *java.Reader) []MapDecoration {
		return java.ReadSlice(r, 1024, func(r *java.Reader) MapDecoration {
			return MapDecoration{
				Type: r.VarInt(),
				X:    r.Int8(),
				Y:    r.Int8(),
				Rot:  r.Int8(),
				Name: java.ReadOptional(r, (*java.Reader).NetworkNBT),
			}
		})
	})
	p.ColorPatch.Width = r.Byte()
	if p.ColorPatch.Width > 0 && r.Err() == nil {
		p.ColorPatch.Height = r.Byte()
		p.ColorPatch.StartX = r.Byte()
		p.ColorPatch.StartY = r.Byte()
		p.ColorPatch.MapColors = r.ByteArray()
	}
}

// PlayS2CInitializeBorderPacket is Play S2C 0x2C.
type PlayS2CInitializeBorderPacket struct {
	NewCenterX         float64
	NewCenterZ         float64
	OldSize            float64
	NewSize            float64
	LerpTime           int64
	NewAbsoluteMaxSize int32
	WarningBlocks      int32
	WarningTime        int32
}

func (p *PlayS2CInitializeBorderPacket) ID() int32 { return PlayS2CInitializeBorder }
func (p *PlayS2CInitializeBorderPacket) Encode(w *java.Writer) {
	w.Float64(p.NewCenterX)
	w.Float64(p.NewCenterZ)
	w.Float64(p.OldSize)
	w.Float64(p.NewSize)
	w.VarLong(p.LerpTime)
	w.VarInt(p.NewAbsoluteMaxSize)
	w.VarInt(p.WarningBlocks)
	w.VarInt(p.WarningTime)
}
func (p *PlayS2CInitializeBorderPacket) Decode(r *java.Reader) {
	p.NewCenterX = r.Float64()
	p.NewCenterZ = r.Float64()
	p.OldSize = r.Float64()
	p.NewSize = r.Float64()
	p.LerpTime = r.VarLong()
	p.NewAbsoluteMaxSize = r.VarInt()
	p.WarningBlocks = r.VarInt()
	p.WarningTime = r.VarInt()
}

// PlayS2CSetBorderCenterPacket is Play S2C 0x5A.
type PlayS2CSetBorderCenterPacket struct{ CenterX, CenterZ float64 }

func (p *PlayS2CSetBorderCenterPacket) ID() int32 { return PlayS2CSetBorderCenter }
func (p *PlayS2CSetBorderCenterPacket) Encode(w *java.Writer) {
	w.Float64(p.CenterX)
	w.Float64(p.CenterZ)
}
func (p *PlayS2CSetBorderCenterPacket) Decode(r *java.Reader) {
	p.CenterX = r.Float64()
	p.CenterZ = r.Float64()
}

// PlayS2CSetBorderLerpSizePacket is Play S2C 0x5B.
type PlayS2CSetBorderLerpSizePacket struct {
	OldSize  float64
	NewSize  float64
	LerpTime int64
}

func (p *PlayS2CSetBorderLerpSizePacket) ID() int32 { return PlayS2CSetBorderLerpSize }
func (p *PlayS2CSetBorderLerpSizePacket) Encode(w *java.Writer) {
	w.Float64(p.OldSize)
	w.Float64(p.NewSize)
	w.VarLong(p.LerpTime)
}
func (p *PlayS2CSetBorderLerpSizePacket) Decode(r *java.Reader) {
	p.OldSize = r.Float64()
	p.NewSize = r.Float64()
	p.LerpTime = r.VarLong()
}

// PlayS2CSetBorderSizePacket is Play S2C 0x5C.
type PlayS2CSetBorderSizePacket struct{ Size float64 }

func (p *PlayS2CSetBorderSizePacket) ID() int32             { return PlayS2CSetBorderSize }
func (p *PlayS2CSetBorderSizePacket) Encode(w *java.Writer) { w.Float64(p.Size) }
func (p *PlayS2CSetBorderSizePacket) Decode(r *java.Reader) { p.Size = r.Float64() }

// PlayS2CSetBorderWarningDelayPacket is Play S2C 0x5D.
type PlayS2CSetBorderWarningDelayPacket struct{ WarningDelay int32 }

func (p *PlayS2CSetBorderWarningDelayPacket) ID() int32             { return PlayS2CSetBorderWarningDelay }
func (p *PlayS2CSetBorderWarningDelayPacket) Encode(w *java.Writer) { w.VarInt(p.WarningDelay) }
func (p *PlayS2CSetBorderWarningDelayPacket) Decode(r *java.Reader) { p.WarningDelay = r.VarInt() }

// PlayS2CSetBorderWarningDistancePacket is Play S2C 0x5E.
type PlayS2CSetBorderWarningDistancePacket struct{ WarningBlocks int32 }

func (p *PlayS2CSetBorderWarningDistancePacket) ID() int32             { return PlayS2CSetBorderWarningDistance }
func (p *PlayS2CSetBorderWarningDistancePacket) Encode(w *java.Writer) { w.VarInt(p.WarningBlocks) }
func (p *PlayS2CSetBorderWarningDistancePacket) Decode(r *java.Reader) { p.WarningBlocks = r.VarInt() }

// PlayS2CSetCameraPacket is Play S2C 0x5F.
type PlayS2CSetCameraPacket struct{ CameraID int32 }

func (p *PlayS2CSetCameraPacket) ID() int32             { return PlayS2CSetCamera }
func (p *PlayS2CSetCameraPacket) Encode(w *java.Writer) { w.VarInt(p.CameraID) }
func (p *PlayS2CSetCameraPacket) Decode(r *java.Reader) { p.CameraID = r.VarInt() }

// PlayS2CServerDataPacket is Play S2C 0x58.
type PlayS2CServerDataPacket struct {
	MOTD      any
	IconBytes java.Optional[[]byte]
}

func (p *PlayS2CServerDataPacket) ID() int32 { return PlayS2CServerData }
func (p *PlayS2CServerDataPacket) Encode(w *java.Writer) {
	_ = w.NetworkNBT(p.MOTD)
	java.WriteOptional(w, p.IconBytes, (*java.Writer).ByteArray)
}
func (p *PlayS2CServerDataPacket) Decode(r *java.Reader) {
	p.MOTD = r.NetworkNBT()
	p.IconBytes = java.ReadOptional(r, (*java.Reader).ByteArray)
}

// PlayS2CStartConfigurationPacket is Play S2C 0x78.
type PlayS2CStartConfigurationPacket struct{}

func (p *PlayS2CStartConfigurationPacket) ID() int32           { return PlayS2CStartConfiguration }
func (p *PlayS2CStartConfigurationPacket) Encode(*java.Writer) {}
func (p *PlayS2CStartConfigurationPacket) Decode(*java.Reader) {}

// PlayS2CUpdateTagsPacket is Play S2C 0x89.
type PlayS2CUpdateTagsPacket struct{ Registries []RegistryTags }

func (p *PlayS2CUpdateTagsPacket) ID() int32             { return PlayS2CUpdateTags }
func (p *PlayS2CUpdateTagsPacket) Encode(w *java.Writer) { encodeTagRegistries(w, p.Registries) }
func (p *PlayS2CUpdateTagsPacket) Decode(r *java.Reader) { p.Registries = decodeTagRegistries(r) }

// PlayS2CKeepAlivePacket is Play S2C 0x2D.
type PlayS2CKeepAlivePacket struct{ KeepAliveID int64 }

func (p *PlayS2CKeepAlivePacket) ID() int32             { return PlayS2CKeepAlive }
func (p *PlayS2CKeepAlivePacket) Encode(w *java.Writer) { w.Int64(p.KeepAliveID) }
func (p *PlayS2CKeepAlivePacket) Decode(r *java.Reader) { p.KeepAliveID = r.Int64() }

// PlayS2CPingPacket is Play S2C 0x3E.
type PlayS2CPingPacket struct{ Parameter int32 }

func (p *PlayS2CPingPacket) ID() int32             { return PlayS2CPing }
func (p *PlayS2CPingPacket) Encode(w *java.Writer) { w.Int32(p.Parameter) }
func (p *PlayS2CPingPacket) Decode(r *java.Reader) { p.Parameter = r.Int32() }

// PlayS2CPongResponsePacket is Play S2C 0x3F.
type PlayS2CPongResponsePacket struct{ Time int64 }

func (p *PlayS2CPongResponsePacket) ID() int32             { return PlayS2CPongResponse }
func (p *PlayS2CPongResponsePacket) Encode(w *java.Writer) { w.Int64(p.Time) }
func (p *PlayS2CPongResponsePacket) Decode(r *java.Reader) { p.Time = r.Int64() }

// PlayS2CDisconnectPacket is Play S2C 0x20.
type PlayS2CDisconnectPacket struct{ Reason any }

func (p *PlayS2CDisconnectPacket) ID() int32             { return PlayS2CDisconnect }
func (p *PlayS2CDisconnectPacket) Encode(w *java.Writer) { _ = w.NetworkNBT(p.Reason) }
func (p *PlayS2CDisconnectPacket) Decode(r *java.Reader) { p.Reason = r.NetworkNBT() }

// PlayS2CCustomPayloadPacket is Play S2C 0x18.
type PlayS2CCustomPayloadPacket struct {
	Channel string
	Data    []byte
}

func (p *PlayS2CCustomPayloadPacket) ID() int32 { return PlayS2CCustomPayload }
func (p *PlayS2CCustomPayloadPacket) Encode(w *java.Writer) {
	w.String(p.Channel)
	w.Bytes(p.Data)
}
func (p *PlayS2CCustomPayloadPacket) Decode(r *java.Reader) {
	p.Channel = r.String()
	p.Data = r.Bytes()
}

// PlayS2CResourcePackPopPacket is Play S2C 0x51.
type PlayS2CResourcePackPopPacket struct{ UUID java.Optional[[16]byte] }

func (p *PlayS2CResourcePackPopPacket) ID() int32 { return PlayS2CResourcePackPop }
func (p *PlayS2CResourcePackPopPacket) Encode(w *java.Writer) {
	java.WriteOptional(w, p.UUID, (*java.Writer).UUID)
}
func (p *PlayS2CResourcePackPopPacket) Decode(r *java.Reader) {
	p.UUID = java.ReadOptional(r, (*java.Reader).UUID)
}

// PlayS2CResourcePackPushPacket is Play S2C 0x52.
type PlayS2CResourcePackPushPacket struct {
	UUID     [16]byte
	URL      string
	Hash     string
	Required bool
	Prompt   java.Optional[any]
}

func (p *PlayS2CResourcePackPushPacket) ID() int32 { return PlayS2CResourcePackPush }
func (p *PlayS2CResourcePackPushPacket) Encode(w *java.Writer) {
	w.UUID(p.UUID)
	w.String(p.URL)
	w.String(p.Hash)
	w.Bool(p.Required)
	java.WriteOptional(w, p.Prompt, func(w *java.Writer, v any) { _ = w.NetworkNBT(v) })
}
func (p *PlayS2CResourcePackPushPacket) Decode(r *java.Reader) {
	p.UUID = r.UUID()
	p.URL = r.String()
	p.Hash = r.StringMax(40)
	p.Required = r.Bool()
	p.Prompt = java.ReadOptional(r, (*java.Reader).NetworkNBT)
}

// PlayS2CTransferPacket is Play S2C 0x84.
type PlayS2CTransferPacket struct {
	Host string
	Port int32
}

func (p *PlayS2CTransferPacket) ID() int32 { return PlayS2CTransfer }
func (p *PlayS2CTransferPacket) Encode(w *java.Writer) {
	w.String(p.Host)
	w.VarInt(p.Port)
}
func (p *PlayS2CTransferPacket) Decode(r *java.Reader) {
	p.Host = r.String()
	p.Port = r.VarInt()
}

// PlayS2CCookieRequestPacket is Play S2C 0x15.
type PlayS2CCookieRequestPacket struct{ Key string }

func (p *PlayS2CCookieRequestPacket) ID() int32             { return PlayS2CCookieRequest }
func (p *PlayS2CCookieRequestPacket) Encode(w *java.Writer) { w.String(p.Key) }
func (p *PlayS2CCookieRequestPacket) Decode(r *java.Reader) { p.Key = r.String() }

// PlayS2CStoreCookiePacket is Play S2C 0x7A.
type PlayS2CStoreCookiePacket struct {
	Key     string
	Payload []byte
}

func (p *PlayS2CStoreCookiePacket) ID() int32 { return PlayS2CStoreCookie }
func (p *PlayS2CStoreCookiePacket) Encode(w *java.Writer) {
	w.String(p.Key)
	w.ByteArray(p.Payload)
}
func (p *PlayS2CStoreCookiePacket) Decode(r *java.Reader) {
	p.Key = r.String()
	p.Payload = r.ByteArrayMax(5120)
}

// PlayS2CPlayerLookAtPacket is Play S2C 0x48.
type PlayS2CPlayerLookAtPacket struct {
	FromAnchor int32
	X, Y, Z    float64
	AtEntity   bool
	EntityID   int32
	ToAnchor   int32
}

func (p *PlayS2CPlayerLookAtPacket) ID() int32 { return PlayS2CPlayerLookAt }
func (p *PlayS2CPlayerLookAtPacket) Encode(w *java.Writer) {
	w.VarInt(p.FromAnchor)
	w.Float64(p.X)
	w.Float64(p.Y)
	w.Float64(p.Z)
	w.Bool(p.AtEntity)
	if p.AtEntity {
		w.VarInt(p.EntityID)
		w.VarInt(p.ToAnchor)
	}
}
func (p *PlayS2CPlayerLookAtPacket) Decode(r *java.Reader) {
	p.FromAnchor = r.VarInt()
	p.X, p.Y, p.Z = r.Float64(), r.Float64(), r.Float64()
	p.AtEntity = r.Bool()
	if p.AtEntity {
		p.EntityID = r.VarInt()
		p.ToAnchor = r.VarInt()
	}
}

// PlayS2CPlayerCombatEndPacket is Play S2C 0x43.
type PlayS2CPlayerCombatEndPacket struct{ Duration int32 }

func (p *PlayS2CPlayerCombatEndPacket) ID() int32             { return PlayS2CPlayerCombatEnd }
func (p *PlayS2CPlayerCombatEndPacket) Encode(w *java.Writer) { w.VarInt(p.Duration) }
func (p *PlayS2CPlayerCombatEndPacket) Decode(r *java.Reader) { p.Duration = r.VarInt() }

// PlayS2CPlayerCombatEnterPacket is Play S2C 0x44.
type PlayS2CPlayerCombatEnterPacket struct{}

func (p *PlayS2CPlayerCombatEnterPacket) ID() int32           { return PlayS2CPlayerCombatEnter }
func (p *PlayS2CPlayerCombatEnterPacket) Encode(*java.Writer) {}
func (p *PlayS2CPlayerCombatEnterPacket) Decode(*java.Reader) {}

// PlayS2CPlayerCombatKillPacket is Play S2C 0x45.
type PlayS2CPlayerCombatKillPacket struct {
	PlayerID int32
	Message  any
}

func (p *PlayS2CPlayerCombatKillPacket) ID() int32 { return PlayS2CPlayerCombatKill }
func (p *PlayS2CPlayerCombatKillPacket) Encode(w *java.Writer) {
	w.VarInt(p.PlayerID)
	_ = w.NetworkNBT(p.Message)
}
func (p *PlayS2CPlayerCombatKillPacket) Decode(r *java.Reader) {
	p.PlayerID = r.VarInt()
	p.Message = r.NetworkNBT()
}

// PlayS2CSelectAdvancementsTabPacket is Play S2C 0x57.
type PlayS2CSelectAdvancementsTabPacket struct{ Tab java.Optional[string] }

func (p *PlayS2CSelectAdvancementsTabPacket) ID() int32 { return PlayS2CSelectAdvancementsTab }
func (p *PlayS2CSelectAdvancementsTabPacket) Encode(w *java.Writer) {
	java.WriteOptional(w, p.Tab, (*java.Writer).String)
}
func (p *PlayS2CSelectAdvancementsTabPacket) Decode(r *java.Reader) {
	p.Tab = java.ReadOptional(r, (*java.Reader).String)
}

// PlayS2CTickingStatePacket is Play S2C 0x82.
type PlayS2CTickingStatePacket struct {
	TickRate float32
	IsFrozen bool
}

func (p *PlayS2CTickingStatePacket) ID() int32 { return PlayS2CTickingState }
func (p *PlayS2CTickingStatePacket) Encode(w *java.Writer) {
	w.Float32(p.TickRate)
	w.Bool(p.IsFrozen)
}
func (p *PlayS2CTickingStatePacket) Decode(r *java.Reader) {
	p.TickRate = r.Float32()
	p.IsFrozen = r.Bool()
}

// PlayS2CTickingStepPacket is Play S2C 0x83.
type PlayS2CTickingStepPacket struct{ TickSteps int32 }

func (p *PlayS2CTickingStepPacket) ID() int32             { return PlayS2CTickingStep }
func (p *PlayS2CTickingStepPacket) Encode(w *java.Writer) { w.VarInt(p.TickSteps) }
func (p *PlayS2CTickingStepPacket) Decode(r *java.Reader) { p.TickSteps = r.VarInt() }

// PlayS2CLowDiskSpaceWarningPacket is Play S2C 0x33.
type PlayS2CLowDiskSpaceWarningPacket struct{}

func (p *PlayS2CLowDiskSpaceWarningPacket) ID() int32           { return PlayS2CLowDiskSpaceWarning }
func (p *PlayS2CLowDiskSpaceWarningPacket) Encode(*java.Writer) {}
func (p *PlayS2CLowDiskSpaceWarningPacket) Decode(*java.Reader) {}

// PlayS2CPostEffectsPacket is Play S2C 0x53.
type PlayS2CPostEffectsPacket struct{ Effects []string }

func (p *PlayS2CPostEffectsPacket) ID() int32 { return PlayS2CPostEffects }
func (p *PlayS2CPostEffectsPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Effects, (*java.Writer).String)
}
func (p *PlayS2CPostEffectsPacket) Decode(r *java.Reader) {
	p.Effects = java.ReadSlice(r, 256, (*java.Reader).String)
}

// PlayS2CCustomReportDetailsPacket is Play S2C 0x8B.
type PlayS2CCustomReportDetailsPacket struct{ Details []ReportDetail }

func (p *PlayS2CCustomReportDetailsPacket) ID() int32 { return PlayS2CCustomReportDetails }
func (p *PlayS2CCustomReportDetailsPacket) Encode(w *java.Writer) {
	java.WriteSlice(w, p.Details, func(w *java.Writer, d ReportDetail) {
		w.String(d.Title)
		w.String(d.Description)
	})
}
func (p *PlayS2CCustomReportDetailsPacket) Decode(r *java.Reader) {
	p.Details = java.ReadSlice(r, 32, func(r *java.Reader) ReportDetail {
		return ReportDetail{Title: r.StringMax(128), Description: r.StringMax(4096)}
	})
}

// PlayS2CServerLinksPacket is Play S2C 0x8C.
type PlayS2CServerLinksPacket struct{ Links []ServerLink }

func (p *PlayS2CServerLinksPacket) ID() int32             { return PlayS2CServerLinks }
func (p *PlayS2CServerLinksPacket) Encode(w *java.Writer) { encodeServerLinks(w, p.Links) }
func (p *PlayS2CServerLinksPacket) Decode(r *java.Reader) { p.Links = decodeServerLinks(r) }

// PlayS2CClearDialogPacket is Play S2C 0x8E.
type PlayS2CClearDialogPacket struct{}

func (p *PlayS2CClearDialogPacket) ID() int32           { return PlayS2CClearDialog }
func (p *PlayS2CClearDialogPacket) Encode(*java.Writer) {}
func (p *PlayS2CClearDialogPacket) Decode(*java.Reader) {}

// PlayS2CShowDialogPacket is Play S2C 0x8F.
// DialogID encodes a registry Holder<Dialog> reference (written as id+1); when
// unset, Dialog is encoded as inline network NBT preceded by VarInt(0).
type PlayS2CShowDialogPacket struct {
	DialogID java.Optional[int32]
	Dialog   any
}

func (p *PlayS2CShowDialogPacket) ID() int32 { return PlayS2CShowDialog }
func (p *PlayS2CShowDialogPacket) Encode(w *java.Writer) {
	if p.DialogID.Set {
		w.VarInt(p.DialogID.Val + 1)
		return
	}
	w.VarInt(0)
	_ = w.NetworkNBT(p.Dialog)
}
func (p *PlayS2CShowDialogPacket) Decode(r *java.Reader) {
	ref := r.VarInt()
	if r.Err() != nil {
		return
	}
	switch {
	case ref == 0:
		p.DialogID = java.None[int32]()
		p.Dialog = r.NetworkNBT()
	case ref > 0:
		p.DialogID = java.Some(ref - 1)
		p.Dialog = nil
	default:
		r.Failf("v777: invalid dialog holder id %d", ref)
	}
}
