package c2225

import (
	"github.com/dm-vev/adamant/net/bedrock/proto/v2193"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2225"
)

// The converters of what the codec packages code by hand. The types alike
// in both convert by a Go conversion; the unions convert kind by kind,
// with the converters convert_gen.go writes of the types convertTypes
// lists.

func upGameRule(in *v2193.GameRule) v2225.GameRule   { return v2225.GameRule(*in) }
func downGameRule(in *v2225.GameRule) v2193.GameRule { return v2193.GameRule(*in) }

func upItemInstance(in *v2193.ItemInstance) v2225.ItemInstance {
	return v2225.ItemInstance{StackNetworkID: in.StackNetworkID, Stack: v2225.ItemStack(in.Stack)}
}

func downItemInstance(in *v2225.ItemInstance) v2193.ItemInstance {
	return v2193.ItemInstance{StackNetworkID: in.StackNetworkID, Stack: v2193.ItemStack(in.Stack)}
}

func upStackRequestItem(in *v2193.StackRequestItem) v2225.StackRequestItem {
	return v2225.StackRequestItem(*in)
}

func downStackRequestItem(in *v2225.StackRequestItem) v2193.StackRequestItem {
	return v2193.StackRequestItem(*in)
}

func upRecipeIngredient(in *v2193.RecipeIngredient) v2225.RecipeIngredient {
	return v2225.RecipeIngredient{Descriptor: upItemDescriptor(in.Descriptor), Count: in.Count}
}

func downRecipeIngredient(in *v2225.RecipeIngredient) v2193.RecipeIngredient {
	return v2193.RecipeIngredient{Descriptor: downItemDescriptor(in.Descriptor), Count: in.Count}
}

func upItemDescriptor(d v2193.ItemDescriptor) v2225.ItemDescriptor {
	switch d := d.(type) {
	case *v2193.InvalidItemDescriptor:
		if d == nil {
			return nil
		}
		x := upInvalidItemDescriptor(d)
		return &x
	case *v2193.DefaultItemDescriptor:
		if d == nil {
			return nil
		}
		x := upDefaultItemDescriptor(d)
		return &x
	case *v2193.MoLangItemDescriptor:
		if d == nil {
			return nil
		}
		x := upMoLangItemDescriptor(d)
		return &x
	case *v2193.ItemTagItemDescriptor:
		if d == nil {
			return nil
		}
		x := upItemTagItemDescriptor(d)
		return &x
	}
	return nil
}

func downItemDescriptor(d v2225.ItemDescriptor) v2193.ItemDescriptor {
	switch d := d.(type) {
	case *v2225.InvalidItemDescriptor:
		if d == nil {
			return nil
		}
		x := downInvalidItemDescriptor(d)
		return &x
	case *v2225.DefaultItemDescriptor:
		if d == nil {
			return nil
		}
		x := downDefaultItemDescriptor(d)
		return &x
	case *v2225.MoLangItemDescriptor:
		if d == nil {
			return nil
		}
		x := downMoLangItemDescriptor(d)
		return &x
	case *v2225.ItemTagItemDescriptor:
		if d == nil {
			return nil
		}
		x := downItemTagItemDescriptor(d)
		return &x
	}
	return nil
}

// upStackRequestAction converts an action of a stack request kind by kind.
func upStackRequestAction(in *v2193.StackRequestAction) v2225.StackRequestAction {
	if in == nil || *in == nil {
		return nil
	}
	switch a := (*in).(type) {
	case *v2193.TakeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upTakeStackRequestAction(a)
		return &x
	case *v2193.PlaceStackRequestAction:
		if a == nil {
			return nil
		}
		x := upPlaceStackRequestAction(a)
		return &x
	case *v2193.SwapStackRequestAction:
		if a == nil {
			return nil
		}
		x := upSwapStackRequestAction(a)
		return &x
	case *v2193.DropStackRequestAction:
		if a == nil {
			return nil
		}
		x := upDropStackRequestAction(a)
		return &x
	case *v2193.DestroyStackRequestAction:
		if a == nil {
			return nil
		}
		x := upDestroyStackRequestAction(a)
		return &x
	case *v2193.ConsumeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upConsumeStackRequestAction(a)
		return &x
	case *v2193.CreateStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCreateStackRequestAction(a)
		return &x
	case *v2193.LabTableCombineStackRequestAction:
		if a == nil {
			return nil
		}
		x := upLabTableCombineStackRequestAction(a)
		return &x
	case *v2193.BeaconPaymentStackRequestAction:
		if a == nil {
			return nil
		}
		x := upBeaconPaymentStackRequestAction(a)
		return &x
	case *v2193.MineBlockStackRequestAction:
		if a == nil {
			return nil
		}
		x := upMineBlockStackRequestAction(a)
		return &x
	case *v2193.CraftRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftRecipeStackRequestAction(a)
		return &x
	case *v2193.AutoCraftRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upAutoCraftRecipeStackRequestAction(a)
		return &x
	case *v2193.CraftCreativeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftCreativeStackRequestAction(a)
		return &x
	case *v2193.CraftRecipeOptionalStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftRecipeOptionalStackRequestAction(a)
		return &x
	case *v2193.CraftGrindstoneRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftGrindstoneRecipeStackRequestAction(a)
		return &x
	case *v2193.CraftLoomRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftLoomRecipeStackRequestAction(a)
		return &x
	case *v2193.CraftNonImplementedStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftNonImplementedStackRequestAction(a)
		return &x
	case *v2193.CraftResultsDeprecatedStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftResultsDeprecatedStackRequestAction(a)
		return &x
	}
	return nil
}

// downStackRequestAction converts an action of a stack request kind by
// kind. The reserved craft of 2225 has no form in 2193: it is nil, which
// fixDownItemStackRequest leaves out of its request.
func downStackRequestAction(in *v2225.StackRequestAction) v2193.StackRequestAction {
	if in == nil || *in == nil {
		return nil
	}
	switch a := (*in).(type) {
	case *v2225.TakeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downTakeStackRequestAction(a)
		return &x
	case *v2225.PlaceStackRequestAction:
		if a == nil {
			return nil
		}
		x := downPlaceStackRequestAction(a)
		return &x
	case *v2225.SwapStackRequestAction:
		if a == nil {
			return nil
		}
		x := downSwapStackRequestAction(a)
		return &x
	case *v2225.DropStackRequestAction:
		if a == nil {
			return nil
		}
		x := downDropStackRequestAction(a)
		return &x
	case *v2225.DestroyStackRequestAction:
		if a == nil {
			return nil
		}
		x := downDestroyStackRequestAction(a)
		return &x
	case *v2225.ConsumeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downConsumeStackRequestAction(a)
		return &x
	case *v2225.CreateStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCreateStackRequestAction(a)
		return &x
	case *v2225.LabTableCombineStackRequestAction:
		if a == nil {
			return nil
		}
		x := downLabTableCombineStackRequestAction(a)
		return &x
	case *v2225.BeaconPaymentStackRequestAction:
		if a == nil {
			return nil
		}
		x := downBeaconPaymentStackRequestAction(a)
		return &x
	case *v2225.MineBlockStackRequestAction:
		if a == nil {
			return nil
		}
		x := downMineBlockStackRequestAction(a)
		return &x
	case *v2225.CraftRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftRecipeStackRequestAction(a)
		return &x
	case *v2225.AutoCraftRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downAutoCraftRecipeStackRequestAction(a)
		return &x
	case *v2225.CraftCreativeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftCreativeStackRequestAction(a)
		return &x
	case *v2225.CraftRecipeOptionalStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftRecipeOptionalStackRequestAction(a)
		return &x
	case *v2225.CraftGrindstoneRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftGrindstoneRecipeStackRequestAction(a)
		return &x
	case *v2225.CraftLoomRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftLoomRecipeStackRequestAction(a)
		return &x
	case *v2225.CraftNonImplementedStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftNonImplementedStackRequestAction(a)
		return &x
	case *v2225.CraftResultsDeprecatedStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftResultsDeprecatedStackRequestAction(a)
		return &x
	}
	return nil
}

func upTransactionData(d v2193.InventoryTransactionData) v2225.InventoryTransactionData {
	switch d := d.(type) {
	case *v2193.NormalTransactionData:
		if d == nil {
			return nil
		}
		x := upNormalTransactionData(d)
		return &x
	case *v2193.MismatchTransactionData:
		if d == nil {
			return nil
		}
		x := upMismatchTransactionData(d)
		return &x
	case *v2193.UseItemTransactionData:
		if d == nil {
			return nil
		}
		x := upUseItemTransactionData(d)
		return &x
	case *v2193.UseItemOnEntityTransactionData:
		if d == nil {
			return nil
		}
		// The Hand of 2225 is zero: the main hand, as 2193 meant.
		x := upUseItemOnEntityTransactionData(d)
		return &x
	case *v2193.ReleaseItemTransactionData:
		if d == nil {
			return nil
		}
		x := upReleaseItemTransactionData(d)
		return &x
	}
	return nil
}

func downTransactionData(d v2225.InventoryTransactionData) v2193.InventoryTransactionData {
	switch d := d.(type) {
	case *v2225.NormalTransactionData:
		if d == nil {
			return nil
		}
		x := downNormalTransactionData(d)
		return &x
	case *v2225.MismatchTransactionData:
		if d == nil {
			return nil
		}
		x := downMismatchTransactionData(d)
		return &x
	case *v2225.UseItemTransactionData:
		if d == nil {
			return nil
		}
		x := downUseItemTransactionData(d)
		return &x
	case *v2225.UseItemOnEntityTransactionData:
		if d == nil {
			return nil
		}
		x := downUseItemOnEntityTransactionData(d)
		return &x
	case *v2225.ReleaseItemTransactionData:
		if d == nil {
			return nil
		}
		x := downReleaseItemTransactionData(d)
		return &x
	}
	return nil
}

func upInventoryTransactionPacket(in *v2193.InventoryTransactionPacket) *v2225.InventoryTransactionPacket {
	td := upTransactionData(in.TransactionData)
	if td == nil {
		td = &v2225.NormalTransactionData{}
	}
	out := &v2225.InventoryTransactionPacket{LegacyRequestID: in.LegacyRequestID, TransactionData: td}
	if in.LegacySetItemSlots != nil {
		out.LegacySetItemSlots = make([]v2225.LegacySetItemSlot, len(in.LegacySetItemSlots))
		for i := range in.LegacySetItemSlots {
			out.LegacySetItemSlots[i] = upLegacySetItemSlot(&in.LegacySetItemSlots[i])
		}
	}
	if in.Actions != nil {
		out.Actions = make([]v2225.InventoryAction, len(in.Actions))
		for i := range in.Actions {
			out.Actions[i] = upInventoryAction(&in.Actions[i])
		}
	}
	return out
}

func downInventoryTransactionPacket(in *v2225.InventoryTransactionPacket) *v2193.InventoryTransactionPacket {
	td := downTransactionData(in.TransactionData)
	if td == nil {
		td = &v2193.NormalTransactionData{}
	}
	out := &v2193.InventoryTransactionPacket{LegacyRequestID: in.LegacyRequestID, TransactionData: td}
	if in.LegacySetItemSlots != nil {
		out.LegacySetItemSlots = make([]v2193.LegacySetItemSlot, len(in.LegacySetItemSlots))
		for i := range in.LegacySetItemSlots {
			out.LegacySetItemSlots[i] = downLegacySetItemSlot(&in.LegacySetItemSlots[i])
		}
	}
	if in.Actions != nil {
		out.Actions = make([]v2193.InventoryAction, len(in.Actions))
		for i := range in.Actions {
			out.Actions[i] = downInventoryAction(&in.Actions[i])
		}
	}
	return out
}

// upPlayerListEntry converts an entry of the player list. The PlayFab ID
// 2193 sends in the skin goes in the entry in 2225, whose skin has none.
func upPlayerListEntry(in *v2193.PlayerListEntry) v2225.PlayerListEntry {
	return v2225.PlayerListEntry{
		ActionType:     in.ActionType,
		UUID:           in.UUID,
		EntityUniqueID: in.EntityUniqueID,
		Username:       in.Username,
		XUID:           in.XUID,
		PlayFabID:      in.Skin.PlayFabID,
		PlatformChatID: in.PlatformChatID,
		BuildPlatform:  in.BuildPlatform,
		Skin:           upSkin(&in.Skin),
		Teacher:        in.Teacher,
		Host:           in.Host,
		SubClient:      in.SubClient,
		PlayerColour:   in.PlayerColour,
	}
}

// downPlayerListEntry converts an entry of the player list back: the
// PlayFab ID of the entry goes in the skin, or, if the entry has none, the
// one the skin of the model keeps.
func downPlayerListEntry(in *v2225.PlayerListEntry) v2193.PlayerListEntry {
	out := v2193.PlayerListEntry{
		ActionType:     in.ActionType,
		UUID:           in.UUID,
		EntityUniqueID: in.EntityUniqueID,
		Username:       in.Username,
		XUID:           in.XUID,
		PlatformChatID: in.PlatformChatID,
		BuildPlatform:  in.BuildPlatform,
		Skin:           downSkin(&in.Skin),
		Teacher:        in.Teacher,
		Host:           in.Host,
		SubClient:      in.SubClient,
		PlayerColour:   in.PlayerColour,
	}
	if in.PlayFabID != "" {
		out.Skin.PlayFabID = in.PlayFabID
	}
	return out
}

// upSkin converts a skin, which has no PlayFab ID on the wire of 2225: it
// keeps that of 2193 in the field the codec of 2225 leaves out.
func upSkin(in *v2193.Skin) v2225.Skin {
	out := v2225.Skin{
		PlayFabID:                 in.PlayFabID,
		SkinID:                    in.SkinID,
		SkinResourcePatch:         in.SkinResourcePatch,
		SkinImageWidth:            in.SkinImageWidth,
		SkinImageHeight:           in.SkinImageHeight,
		SkinData:                  in.SkinData,
		CapeImageWidth:            in.CapeImageWidth,
		CapeImageHeight:           in.CapeImageHeight,
		CapeData:                  in.CapeData,
		SkinGeometry:              in.SkinGeometry,
		GeometryDataEngineVersion: in.GeometryDataEngineVersion,
		AnimationData:             in.AnimationData,
		CapeID:                    in.CapeID,
		FullID:                    in.FullID,
		ArmSize:                   in.ArmSize,
		SkinColour:                in.SkinColour,
		PremiumSkin:               in.PremiumSkin,
		PersonaSkin:               in.PersonaSkin,
		PersonaCapeOnClassicSkin:  in.PersonaCapeOnClassicSkin,
		PrimaryUser:               in.PrimaryUser,
		OverrideAppearance:        in.OverrideAppearance,
		Trusted:                   in.Trusted,
		ProfileHash:               in.ProfileHash,
	}
	if in.Animations != nil {
		out.Animations = make([]v2225.SkinAnimation, len(in.Animations))
		for i := range in.Animations {
			out.Animations[i] = upSkinAnimation(&in.Animations[i])
		}
	}
	if in.PersonaPieces != nil {
		out.PersonaPieces = make([]v2225.PersonaPiece, len(in.PersonaPieces))
		for i := range in.PersonaPieces {
			out.PersonaPieces[i] = upPersonaPiece(&in.PersonaPieces[i])
		}
	}
	if in.PieceTintColours != nil {
		out.PieceTintColours = make([]v2225.PersonaPieceTintColour, len(in.PieceTintColours))
		for i := range in.PieceTintColours {
			out.PieceTintColours[i] = v2225.PersonaPieceTintColour(in.PieceTintColours[i])
		}
	}
	return out
}

// downSkin converts a skin back, with the PlayFab ID upSkin kept: that of
// a player list entry is the entry's.
func downSkin(in *v2225.Skin) v2193.Skin {
	out := v2193.Skin{
		PlayFabID:                 in.PlayFabID,
		SkinID:                    in.SkinID,
		SkinResourcePatch:         in.SkinResourcePatch,
		SkinImageWidth:            in.SkinImageWidth,
		SkinImageHeight:           in.SkinImageHeight,
		SkinData:                  in.SkinData,
		CapeImageWidth:            in.CapeImageWidth,
		CapeImageHeight:           in.CapeImageHeight,
		CapeData:                  in.CapeData,
		SkinGeometry:              in.SkinGeometry,
		GeometryDataEngineVersion: in.GeometryDataEngineVersion,
		AnimationData:             in.AnimationData,
		CapeID:                    in.CapeID,
		FullID:                    in.FullID,
		ArmSize:                   in.ArmSize,
		SkinColour:                in.SkinColour,
		PremiumSkin:               in.PremiumSkin,
		PersonaSkin:               in.PersonaSkin,
		PersonaCapeOnClassicSkin:  in.PersonaCapeOnClassicSkin,
		PrimaryUser:               in.PrimaryUser,
		OverrideAppearance:        in.OverrideAppearance,
		Trusted:                   in.Trusted,
		ProfileHash:               in.ProfileHash,
	}
	if in.Animations != nil {
		out.Animations = make([]v2193.SkinAnimation, len(in.Animations))
		for i := range in.Animations {
			out.Animations[i] = downSkinAnimation(&in.Animations[i])
		}
	}
	if in.PersonaPieces != nil {
		out.PersonaPieces = make([]v2193.PersonaPiece, len(in.PersonaPieces))
		for i := range in.PersonaPieces {
			out.PersonaPieces[i] = downPersonaPiece(&in.PersonaPieces[i])
		}
	}
	if in.PieceTintColours != nil {
		out.PieceTintColours = make([]v2193.PersonaPieceTintColour, len(in.PieceTintColours))
		for i := range in.PieceTintColours {
			out.PieceTintColours[i] = v2193.PersonaPieceTintColour(in.PieceTintColours[i])
		}
	}
	return out
}
