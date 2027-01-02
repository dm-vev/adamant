package c2193

import (
	"github.com/dm-vev/adamant/net/bedrock/proto/v2169"
	"github.com/dm-vev/adamant/net/bedrock/proto/v2193"
)

func upItemInstance(in *v2169.ItemInstance) v2193.ItemInstance {
	return v2193.ItemInstance{StackNetworkID: in.StackNetworkID, Stack: v2193.ItemStack(in.Stack)}
}

func downItemInstance(in *v2193.ItemInstance) v2169.ItemInstance {
	return v2169.ItemInstance{StackNetworkID: in.StackNetworkID, Stack: v2169.ItemStack(in.Stack)}
}

func upStackRequestItem(in *v2169.StackRequestItem) v2193.StackRequestItem {
	return v2193.StackRequestItem(*in)
}

func downStackRequestItem(in *v2193.StackRequestItem) v2169.StackRequestItem {
	return v2169.StackRequestItem(*in)
}

func upRecipeIngredient(in *v2169.RecipeIngredient) v2193.RecipeIngredient {
	return v2193.RecipeIngredient{Descriptor: upItemDescriptor(in.Descriptor), Count: in.Count}
}

func downRecipeIngredient(in *v2193.RecipeIngredient) v2169.RecipeIngredient {
	return v2169.RecipeIngredient{Descriptor: downItemDescriptor(in.Descriptor), Count: in.Count}
}

func upItemDescriptor(d v2169.ItemDescriptor) v2193.ItemDescriptor {
	switch d := d.(type) {
	case *v2169.InvalidItemDescriptor:
		if d == nil {
			return nil
		}
		x := upInvalidItemDescriptor(d)
		return &x
	case *v2169.DefaultItemDescriptor:
		if d == nil {
			return nil
		}
		x := upDefaultItemDescriptor(d)
		return &x
	case *v2169.MoLangItemDescriptor:
		if d == nil {
			return nil
		}
		x := upMoLangItemDescriptor(d)
		return &x
	case *v2169.ItemTagItemDescriptor:
		if d == nil {
			return nil
		}
		x := upItemTagItemDescriptor(d)
		return &x
	}
	return nil
}

func downItemDescriptor(d v2193.ItemDescriptor) v2169.ItemDescriptor {
	switch d := d.(type) {
	case *v2193.InvalidItemDescriptor:
		if d == nil {
			return nil
		}
		x := downInvalidItemDescriptor(d)
		return &x
	case *v2193.DefaultItemDescriptor:
		if d == nil {
			return nil
		}
		x := downDefaultItemDescriptor(d)
		return &x
	case *v2193.MoLangItemDescriptor:
		if d == nil {
			return nil
		}
		x := downMoLangItemDescriptor(d)
		return &x
	case *v2193.ItemTagItemDescriptor:
		if d == nil {
			return nil
		}
		x := downItemTagItemDescriptor(d)
		return &x
	}
	return nil
}

func upPackSetting(in *v2169.PackSetting) v2193.PackSetting {
	return v2193.PackSetting(*in)
}

func downPackSetting(in *v2193.PackSetting) v2169.PackSetting {
	if _, ok := in.Value.([]string); ok {
		return v2169.PackSetting{Name: in.Name, Value: ""}
	}
	return v2169.PackSetting(*in)
}

func upShapeData(in *v2169.ShapeData) v2193.ShapeData {
	if in == nil || *in == nil {
		return nil
	}
	switch s := (*in).(type) {
	case *v2169.LastShape:
		if s == nil {
			return nil
		}
		x := upLastShape(s)
		return &x
	case *v2169.ArrowShape:
		if s == nil {
			return nil
		}
		x := upArrowShape(s)
		return &x
	case *v2169.TextShape:
		if s == nil {
			return nil
		}
		x := upTextShape(s)
		return &x
	case *v2169.BoxShape:
		if s == nil {
			return nil
		}
		x := upBoxShape(s)
		return &x
	case *v2169.LineShape:
		if s == nil {
			return nil
		}
		x := upLineShape(s)
		return &x
	case *v2169.SphereShape:
		if s == nil {
			return nil
		}
		x := upSphereShape(s)
		return &x
	case *v2169.CylinderShape:
		if s == nil {
			return nil
		}
		x := upCylinderShape(s)
		return &x
	case *v2169.PyramidShape:
		if s == nil {
			return nil
		}
		x := upPyramidShape(s)
		return &x
	case *v2169.EllipsoidShape:
		if s == nil {
			return nil
		}
		x := upEllipsoidShape(s)
		return &x
	case *v2169.ConeShape:
		if s == nil {
			return nil
		}
		x := upConeShape(s)
		return &x
	}
	return nil
}

func downShapeData(in *v2193.ShapeData) v2169.ShapeData {
	if in == nil || *in == nil {
		return nil
	}
	switch s := (*in).(type) {
	case *v2193.LastShape:
		if s == nil {
			return nil
		}
		x := downLastShape(s)
		return &x
	case *v2193.ArrowShape:
		if s == nil {
			return nil
		}
		x := downArrowShape(s)
		return &x
	case *v2193.TextShape:
		if s == nil {
			return nil
		}
		x := downTextShape(s)
		return &x
	case *v2193.BoxShape:
		if s == nil {
			return nil
		}
		x := downBoxShape(s)
		return &x
	case *v2193.LineShape:
		if s == nil {
			return nil
		}
		x := downLineShape(s)
		return &x
	case *v2193.SphereShape:
		if s == nil {
			return nil
		}
		x := downSphereShape(s)
		return &x
	case *v2193.CylinderShape:
		if s == nil {
			return nil
		}
		x := downCylinderShape(s)
		return &x
	case *v2193.PyramidShape:
		if s == nil {
			return nil
		}
		x := downPyramidShape(s)
		return &x
	case *v2193.EllipsoidShape:
		if s == nil {
			return nil
		}
		x := downEllipsoidShape(s)
		return &x
	case *v2193.ConeShape:
		if s == nil {
			return nil
		}
		x := downConeShape(s)
		return &x
	}
	return nil
}

func upStackRequestAction(in *v2169.StackRequestAction) v2193.StackRequestAction {
	if in == nil || *in == nil {
		return nil
	}
	switch a := (*in).(type) {
	case *v2169.TakeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upTakeStackRequestAction(a)
		return &x
	case *v2169.PlaceStackRequestAction:
		if a == nil {
			return nil
		}
		x := upPlaceStackRequestAction(a)
		return &x
	case *v2169.SwapStackRequestAction:
		if a == nil {
			return nil
		}
		x := upSwapStackRequestAction(a)
		return &x
	case *v2169.DropStackRequestAction:
		if a == nil {
			return nil
		}
		x := upDropStackRequestAction(a)
		return &x
	case *v2169.DestroyStackRequestAction:
		if a == nil {
			return nil
		}
		x := upDestroyStackRequestAction(a)
		return &x
	case *v2169.ConsumeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upConsumeStackRequestAction(a)
		return &x
	case *v2169.CreateStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCreateStackRequestAction(a)
		return &x
	case *v2169.LabTableCombineStackRequestAction:
		if a == nil {
			return nil
		}
		x := upLabTableCombineStackRequestAction(a)
		return &x
	case *v2169.BeaconPaymentStackRequestAction:
		if a == nil {
			return nil
		}
		x := upBeaconPaymentStackRequestAction(a)
		return &x
	case *v2169.MineBlockStackRequestAction:
		if a == nil {
			return nil
		}
		x := upMineBlockStackRequestAction(a)
		return &x
	case *v2169.CraftRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftRecipeStackRequestAction(a)
		return &x
	case *v2169.AutoCraftRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upAutoCraftRecipeStackRequestAction(a)
		return &x
	case *v2169.CraftCreativeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftCreativeStackRequestAction(a)
		return &x
	case *v2169.CraftRecipeOptionalStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftRecipeOptionalStackRequestAction(a)
		return &x
	case *v2169.CraftGrindstoneRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftGrindstoneRecipeStackRequestAction(a)
		return &x
	case *v2169.CraftLoomRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftLoomRecipeStackRequestAction(a)
		return &x
	case *v2169.CraftNonImplementedStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftNonImplementedStackRequestAction(a)
		return &x
	case *v2169.CraftResultsDeprecatedStackRequestAction:
		if a == nil {
			return nil
		}
		x := upCraftResultsDeprecatedStackRequestAction(a)
		return &x
	}
	return nil
}

func downStackRequestAction(in *v2193.StackRequestAction) v2169.StackRequestAction {
	if in == nil || *in == nil {
		return nil
	}
	switch a := (*in).(type) {
	case *v2193.TakeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downTakeStackRequestAction(a)
		return &x
	case *v2193.PlaceStackRequestAction:
		if a == nil {
			return nil
		}
		x := downPlaceStackRequestAction(a)
		return &x
	case *v2193.SwapStackRequestAction:
		if a == nil {
			return nil
		}
		x := downSwapStackRequestAction(a)
		return &x
	case *v2193.DropStackRequestAction:
		if a == nil {
			return nil
		}
		x := downDropStackRequestAction(a)
		return &x
	case *v2193.DestroyStackRequestAction:
		if a == nil {
			return nil
		}
		x := downDestroyStackRequestAction(a)
		return &x
	case *v2193.ConsumeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downConsumeStackRequestAction(a)
		return &x
	case *v2193.CreateStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCreateStackRequestAction(a)
		return &x
	case *v2193.LabTableCombineStackRequestAction:
		if a == nil {
			return nil
		}
		x := downLabTableCombineStackRequestAction(a)
		return &x
	case *v2193.BeaconPaymentStackRequestAction:
		if a == nil {
			return nil
		}
		x := downBeaconPaymentStackRequestAction(a)
		return &x
	case *v2193.MineBlockStackRequestAction:
		if a == nil {
			return nil
		}
		x := downMineBlockStackRequestAction(a)
		return &x
	case *v2193.CraftRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftRecipeStackRequestAction(a)
		return &x
	case *v2193.AutoCraftRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downAutoCraftRecipeStackRequestAction(a)
		return &x
	case *v2193.CraftCreativeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftCreativeStackRequestAction(a)
		return &x
	case *v2193.CraftRecipeOptionalStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftRecipeOptionalStackRequestAction(a)
		return &x
	case *v2193.CraftGrindstoneRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftGrindstoneRecipeStackRequestAction(a)
		return &x
	case *v2193.CraftLoomRecipeStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftLoomRecipeStackRequestAction(a)
		return &x
	case *v2193.CraftNonImplementedStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftNonImplementedStackRequestAction(a)
		return &x
	case *v2193.CraftResultsDeprecatedStackRequestAction:
		if a == nil {
			return nil
		}
		x := downCraftResultsDeprecatedStackRequestAction(a)
		return &x
	}
	return nil
}

func upTransactionData(d v2169.InventoryTransactionData) v2193.InventoryTransactionData {
	switch d := d.(type) {
	case *v2169.NormalTransactionData:
		if d == nil {
			return nil
		}
		x := upNormalTransactionData(d)
		return &x
	case *v2169.MismatchTransactionData:
		if d == nil {
			return nil
		}
		x := upMismatchTransactionData(d)
		return &x
	case *v2169.UseItemTransactionData:
		if d == nil {
			return nil
		}
		x := upUseItemTransactionData(d)
		return &x
	case *v2169.UseItemOnEntityTransactionData:
		if d == nil {
			return nil
		}
		x := upUseItemOnEntityTransactionData(d)
		return &x
	case *v2169.ReleaseItemTransactionData:
		if d == nil {
			return nil
		}
		x := upReleaseItemTransactionData(d)
		return &x
	}
	return nil
}

func downTransactionData(d v2193.InventoryTransactionData) v2169.InventoryTransactionData {
	switch d := d.(type) {
	case *v2193.NormalTransactionData:
		if d == nil {
			return nil
		}
		x := downNormalTransactionData(d)
		return &x
	case *v2193.MismatchTransactionData:
		if d == nil {
			return nil
		}
		x := downMismatchTransactionData(d)
		return &x
	case *v2193.UseItemTransactionData:
		if d == nil {
			return nil
		}
		x := downUseItemTransactionData(d)
		return &x
	case *v2193.UseItemOnEntityTransactionData:
		if d == nil {
			return nil
		}
		x := downUseItemOnEntityTransactionData(d)
		return &x
	case *v2193.ReleaseItemTransactionData:
		if d == nil {
			return nil
		}
		x := downReleaseItemTransactionData(d)
		return &x
	}
	return nil
}

func upInventoryTransactionPacket(in *v2169.InventoryTransactionPacket) *v2193.InventoryTransactionPacket {
	td := upTransactionData(in.TransactionData)
	if td == nil {
		td = &v2193.NormalTransactionData{}
	}
	out := &v2193.InventoryTransactionPacket{LegacyRequestID: in.LegacyRequestID, TransactionData: td}
	if in.LegacySetItemSlots != nil {
		out.LegacySetItemSlots = make([]v2193.LegacySetItemSlot, len(in.LegacySetItemSlots))
		for i := range in.LegacySetItemSlots {
			out.LegacySetItemSlots[i] = upLegacySetItemSlot(&in.LegacySetItemSlots[i])
		}
	}
	if in.Actions != nil {
		out.Actions = make([]v2193.InventoryAction, len(in.Actions))
		for i := range in.Actions {
			out.Actions[i] = upInventoryAction(&in.Actions[i])
		}
	}
	return out
}

func downInventoryTransactionPacket(in *v2193.InventoryTransactionPacket) *v2169.InventoryTransactionPacket {
	td := downTransactionData(in.TransactionData)
	if td == nil {
		td = &v2169.NormalTransactionData{}
	}
	out := &v2169.InventoryTransactionPacket{LegacyRequestID: in.LegacyRequestID, TransactionData: td}
	if in.LegacySetItemSlots != nil {
		out.LegacySetItemSlots = make([]v2169.LegacySetItemSlot, len(in.LegacySetItemSlots))
		for i := range in.LegacySetItemSlots {
			out.LegacySetItemSlots[i] = downLegacySetItemSlot(&in.LegacySetItemSlots[i])
		}
	}
	if in.Actions != nil {
		out.Actions = make([]v2169.InventoryAction, len(in.Actions))
		for i := range in.Actions {
			out.Actions[i] = downInventoryAction(&in.Actions[i])
		}
	}
	return out
}
