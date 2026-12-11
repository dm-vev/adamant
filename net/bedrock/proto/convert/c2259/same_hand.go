package c2259

// sameHand lists what the codec packages code by hand that has the same
// layout in 2225 and 2259: declarations of the schemas by name, special
// wire types by the name of their Go type.
var sameHand = []string{
	// Special wire types unchanged in 2259.
	"Metadata", "ItemStack", "ItemInstance", "StackRequestItem",
	"Event", "UseItemTransactionData", "GameRule", "AbilityValue", "PackSetting", "ShapeData",
	"InputFlags", "Bitset",
	// Manual declarations unchanged in 2259.
	"ResourcePackClientResponse", "InventoryTransaction", "PlayerUpdateEntityOverrides",
	"ScoreboardEntry", "HeightMap", "RecipeIngredient", "Optional",
}

// convertTypes lists the types the converters of hand_convert.go convert,
// which no field of the schemas holds.
var convertTypes = []string{
	"SkinAnimation", "PersonaPiece", "MaterialReducerOutput",
	"TakeStackRequestAction", "PlaceStackRequestAction", "SwapStackRequestAction", "DropStackRequestAction",
	"DestroyStackRequestAction", "ConsumeStackRequestAction", "CreateStackRequestAction",
	"LabTableCombineStackRequestAction", "BeaconPaymentStackRequestAction", "MineBlockStackRequestAction",
	"CraftRecipeStackRequestAction", "AutoCraftRecipeStackRequestAction", "CraftCreativeStackRequestAction",
	"CraftRecipeOptionalStackRequestAction", "CraftGrindstoneRecipeStackRequestAction",
	"CraftLoomRecipeStackRequestAction", "CraftNonImplementedStackRequestAction",
	"CraftResultsDeprecatedStackRequestAction",
	"InvalidItemDescriptor", "DefaultItemDescriptor", "MoLangItemDescriptor", "ItemTagItemDescriptor",
}
