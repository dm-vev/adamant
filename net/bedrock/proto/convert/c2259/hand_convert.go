package c2259

import (
	"github.com/dm-vev/adamant/net/bedrock/proto"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2225"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2259"
)

func upDisconnectPacket(in *v2225.DisconnectPacket) *v2259.DisconnectPacket {
	out := v2259.DisconnectPacket(*in)
	return &out
}

func downDisconnectPacket(in *v2259.DisconnectPacket) *v2225.DisconnectPacket {
	out := v2225.DisconnectPacket(*in)
	return &out
}

func upTextPacket(in *v2225.TextPacket) *v2259.TextPacket {
	out := &v2259.TextPacket{
		TextType:         in.TextType,
		NeedsTranslation: in.NeedsTranslation,
		SourceName:       in.SourceName,
		Message:          in.Message,
		XUID:             in.XUID,
		PlatformChatID:   in.PlatformChatID,
		FilteredMessage:  in.FilteredMessage,
	}
	if in.Parameters != nil {
		out.Parameters = append([]string(nil), in.Parameters...)
	}
	return out
}

func downTextPacket(in *v2259.TextPacket) *v2225.TextPacket {
	out := &v2225.TextPacket{
		TextType:         in.TextType,
		NeedsTranslation: in.NeedsTranslation,
		SourceName:       in.SourceName,
		Message:          in.Message,
		XUID:             in.XUID,
		PlatformChatID:   in.PlatformChatID,
		FilteredMessage:  in.FilteredMessage,
	}
	if in.Parameters != nil {
		out.Parameters = append([]string(nil), in.Parameters...)
	}
	return out
}

func upSkin(in *v2225.Skin) v2259.Skin {
	out := v2259.Skin{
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
		Trusted:                   proto.Some(in.Trusted),
		ProfileHash:               in.ProfileHash,
	}
	if in.Animations != nil {
		out.Animations = make([]v2259.SkinAnimation, len(in.Animations))
		for i := range in.Animations {
			out.Animations[i] = upSkinAnimation(&in.Animations[i])
		}
	}
	if in.PersonaPieces != nil {
		out.PersonaPieces = make([]v2259.PersonaPiece, len(in.PersonaPieces))
		for i := range in.PersonaPieces {
			out.PersonaPieces[i] = upPersonaPiece(&in.PersonaPieces[i])
		}
	}
	if in.PieceTintColours != nil {
		out.PieceTintColours = make([]v2259.PersonaPieceTintColour, len(in.PieceTintColours))
		for i := range in.PieceTintColours {
			out.PieceTintColours[i] = v2259.PersonaPieceTintColour(in.PieceTintColours[i])
		}
	}
	return out
}

func downSkin(in *v2259.Skin) v2225.Skin {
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
		Trusted:                   in.Trusted.Set && in.Trusted.Val,
		ProfileHash:               in.ProfileHash,
	}
	if in.Animations != nil {
		out.Animations = make([]v2225.SkinAnimation, len(in.Animations))
		for i := range in.Animations {
			out.Animations[i] = downSkinAnimation(&in.Animations[i])
		}
	}
	if in.PersonaPieces != nil {
		out.PersonaPieces = make([]v2225.PersonaPiece, len(in.PersonaPieces))
		for i := range in.PersonaPieces {
			out.PersonaPieces[i] = downPersonaPiece(&in.PersonaPieces[i])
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

func upPlayerListEntry(in *v2225.PlayerListEntry) v2259.PlayerListEntry {
	return v2259.PlayerListEntry{
		ActionType:     in.ActionType,
		UUID:           in.UUID,
		EntityUniqueID: in.EntityUniqueID,
		Username:       in.Username,
		XUID:           in.XUID,
		PlayFabID:      in.PlayFabID,
		PlatformChatID: in.PlatformChatID,
		BuildPlatform:  in.BuildPlatform,
		Skin:           upSkin(&in.Skin),
		Teacher:        in.Teacher,
		Host:           in.Host,
		SubClient:      in.SubClient,
		PlayerColour:   in.PlayerColour,
	}
}

func downPlayerListEntry(in *v2259.PlayerListEntry) v2225.PlayerListEntry {
	return v2225.PlayerListEntry{
		ActionType:     in.ActionType,
		UUID:           in.UUID,
		EntityUniqueID: in.EntityUniqueID,
		Username:       in.Username,
		XUID:           in.XUID,
		PlayFabID:      in.PlayFabID,
		PlatformChatID: in.PlatformChatID,
		BuildPlatform:  in.BuildPlatform,
		Skin:           downSkin(&in.Skin),
		Teacher:        in.Teacher,
		Host:           in.Host,
		SubClient:      in.SubClient,
		PlayerColour:   in.PlayerColour,
	}
}

func upGameRule(in *v2225.GameRule) v2259.GameRule   { return v2259.GameRule(*in) }
func downGameRule(in *v2259.GameRule) v2225.GameRule { return v2225.GameRule(*in) }

func upItemStack(in *v2225.ItemStack) v2259.ItemStack   { return v2259.ItemStack(*in) }
func downItemStack(in *v2259.ItemStack) v2225.ItemStack { return v2225.ItemStack(*in) }

func upItemInstance(in *v2225.ItemInstance) v2259.ItemInstance {
	return v2259.ItemInstance{StackNetworkID: in.StackNetworkID, Stack: v2259.ItemStack(in.Stack)}
}

func downItemInstance(in *v2259.ItemInstance) v2225.ItemInstance {
	return v2225.ItemInstance{StackNetworkID: in.StackNetworkID, Stack: v2225.ItemStack(in.Stack)}
}

func upStackRequestItem(in *v2225.StackRequestItem) v2259.StackRequestItem {
	return v2259.StackRequestItem(*in)
}

func downStackRequestItem(in *v2259.StackRequestItem) v2225.StackRequestItem {
	return v2225.StackRequestItem(*in)
}

func upItemDescriptorCount(in *v2225.ItemDescriptorCount) v2259.ItemDescriptorCount {
	return v2259.ItemDescriptorCount{Descriptor: upItemDescriptor(in.Descriptor), Count: in.Count}
}

func downItemDescriptorCount(in *v2259.ItemDescriptorCount) v2225.ItemDescriptorCount {
	return v2225.ItemDescriptorCount{Descriptor: downItemDescriptor(in.Descriptor), Count: in.Count}
}

func upMaterialReducer(in *v2225.MaterialReducer) v2259.MaterialReducer {
	out := v2259.MaterialReducer{InputItem: v2259.ItemType(in.InputItem)}
	if in.Outputs != nil {
		out.Outputs = make([]v2259.MaterialReducerOutput, len(in.Outputs))
		for i := range in.Outputs {
			out.Outputs[i] = upMaterialReducerOutput(&in.Outputs[i])
		}
	}
	return out
}

func downMaterialReducer(in *v2259.MaterialReducer) v2225.MaterialReducer {
	out := v2225.MaterialReducer{InputItem: v2225.ItemType(in.InputItem)}
	if in.Outputs != nil {
		out.Outputs = make([]v2225.MaterialReducerOutput, len(in.Outputs))
		for i := range in.Outputs {
			out.Outputs[i] = downMaterialReducerOutput(&in.Outputs[i])
		}
	}
	return out
}

func upRecipeIngredient(in *v2225.RecipeIngredient) v2259.RecipeIngredient {
	return v2259.RecipeIngredient{Descriptor: upItemDescriptor(in.Descriptor), Count: in.Count}
}

func downRecipeIngredient(in *v2259.RecipeIngredient) v2225.RecipeIngredient {
	return v2225.RecipeIngredient{Descriptor: downItemDescriptor(in.Descriptor), Count: in.Count}
}

func upItemDescriptor(d v2225.ItemDescriptor) v2259.ItemDescriptor {
	switch d := d.(type) {
	case *v2225.InvalidItemDescriptor:
		x := upInvalidItemDescriptor(d)
		return &x
	case *v2225.DefaultItemDescriptor:
		x := upDefaultItemDescriptor(d)
		return &x
	case *v2225.MoLangItemDescriptor:
		x := upMoLangItemDescriptor(d)
		return &x
	case *v2225.ItemTagItemDescriptor:
		x := upItemTagItemDescriptor(d)
		return &x
	}
	return nil
}

func downItemDescriptor(d v2259.ItemDescriptor) v2225.ItemDescriptor {
	switch d := d.(type) {
	case *v2259.InvalidItemDescriptor:
		x := downInvalidItemDescriptor(d)
		return &x
	case *v2259.DefaultItemDescriptor:
		x := downDefaultItemDescriptor(d)
		return &x
	case *v2259.MoLangItemDescriptor:
		x := downMoLangItemDescriptor(d)
		return &x
	case *v2259.ItemTagItemDescriptor:
		x := downItemTagItemDescriptor(d)
		return &x
	}
	return nil
}

func upStackRequestAction(in *v2225.StackRequestAction) v2259.StackRequestAction {
	switch a := (*in).(type) {
	case *v2225.TakeStackRequestAction:
		x := upTakeStackRequestAction(a)
		return &x
	case *v2225.PlaceStackRequestAction:
		x := upPlaceStackRequestAction(a)
		return &x
	case *v2225.SwapStackRequestAction:
		x := upSwapStackRequestAction(a)
		return &x
	case *v2225.DropStackRequestAction:
		x := upDropStackRequestAction(a)
		return &x
	case *v2225.DestroyStackRequestAction:
		x := upDestroyStackRequestAction(a)
		return &x
	case *v2225.ConsumeStackRequestAction:
		x := upConsumeStackRequestAction(a)
		return &x
	case *v2225.CreateStackRequestAction:
		x := upCreateStackRequestAction(a)
		return &x
	case *v2225.LabTableCombineStackRequestAction:
		x := upLabTableCombineStackRequestAction(a)
		return &x
	case *v2225.BeaconPaymentStackRequestAction:
		x := upBeaconPaymentStackRequestAction(a)
		return &x
	case *v2225.MineBlockStackRequestAction:
		x := upMineBlockStackRequestAction(a)
		return &x
	case *v2225.CraftRecipeStackRequestAction:
		x := upCraftRecipeStackRequestAction(a)
		return &x
	case *v2225.AutoCraftRecipeStackRequestAction:
		x := upAutoCraftRecipeStackRequestAction(a)
		return &x
	case *v2225.CraftCreativeStackRequestAction:
		x := upCraftCreativeStackRequestAction(a)
		return &x
	case *v2225.CraftRecipeOptionalStackRequestAction:
		x := upCraftRecipeOptionalStackRequestAction(a)
		return &x
	case *v2225.CraftGrindstoneRecipeStackRequestAction:
		x := upCraftGrindstoneRecipeStackRequestAction(a)
		return &x
	case *v2225.CraftLoomRecipeStackRequestAction:
		x := upCraftLoomRecipeStackRequestAction(a)
		return &x
	case *v2225.CraftReservedStackRequestAction:
		return &v2259.CraftDiscPressStackRequestAction{TrackSoundEventID: a.ReservedID}
	case *v2225.CraftNonImplementedStackRequestAction:
		x := upCraftNonImplementedStackRequestAction(a)
		return &x
	case *v2225.CraftResultsDeprecatedStackRequestAction:
		x := upCraftResultsDeprecatedStackRequestAction(a)
		return &x
	}
	return nil
}

func downStackRequestAction(in *v2259.StackRequestAction) v2225.StackRequestAction {
	switch a := (*in).(type) {
	case *v2259.TakeStackRequestAction:
		x := downTakeStackRequestAction(a)
		return &x
	case *v2259.PlaceStackRequestAction:
		x := downPlaceStackRequestAction(a)
		return &x
	case *v2259.SwapStackRequestAction:
		x := downSwapStackRequestAction(a)
		return &x
	case *v2259.DropStackRequestAction:
		x := downDropStackRequestAction(a)
		return &x
	case *v2259.DestroyStackRequestAction:
		x := downDestroyStackRequestAction(a)
		return &x
	case *v2259.ConsumeStackRequestAction:
		x := downConsumeStackRequestAction(a)
		return &x
	case *v2259.CreateStackRequestAction:
		x := downCreateStackRequestAction(a)
		return &x
	case *v2259.LabTableCombineStackRequestAction:
		x := downLabTableCombineStackRequestAction(a)
		return &x
	case *v2259.BeaconPaymentStackRequestAction:
		x := downBeaconPaymentStackRequestAction(a)
		return &x
	case *v2259.MineBlockStackRequestAction:
		x := downMineBlockStackRequestAction(a)
		return &x
	case *v2259.CraftRecipeStackRequestAction:
		x := downCraftRecipeStackRequestAction(a)
		return &x
	case *v2259.AutoCraftRecipeStackRequestAction:
		x := downAutoCraftRecipeStackRequestAction(a)
		return &x
	case *v2259.CraftCreativeStackRequestAction:
		x := downCraftCreativeStackRequestAction(a)
		return &x
	case *v2259.CraftRecipeOptionalStackRequestAction:
		x := downCraftRecipeOptionalStackRequestAction(a)
		return &x
	case *v2259.CraftGrindstoneRecipeStackRequestAction:
		x := downCraftGrindstoneRecipeStackRequestAction(a)
		return &x
	case *v2259.CraftLoomRecipeStackRequestAction:
		x := downCraftLoomRecipeStackRequestAction(a)
		return &x
	case *v2259.CraftDiscPressStackRequestAction:
		return &v2225.CraftReservedStackRequestAction{ReservedID: a.TrackSoundEventID}
	case *v2259.CraftNonImplementedStackRequestAction:
		x := downCraftNonImplementedStackRequestAction(a)
		return &x
	case *v2259.CraftResultsDeprecatedStackRequestAction:
		x := downCraftResultsDeprecatedStackRequestAction(a)
		return &x
	}
	return nil
}
