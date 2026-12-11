package nbt

const (
	staticKeyTableBits = 9
	staticKeyTableSize = 1 << staticKeyTableBits
	staticKeyTableMask = staticKeyTableSize - 1

	staticValTableBits = 8
	staticValTableSize = 1 << staticValTableBits
	staticValTableMask = staticValTableSize - 1
)

var (
	staticKeyTable [staticKeyTableSize]string
	staticValTable [staticValTableSize]string
)

func init() {
	commonKeys := [...]string{
		"identifier", "UniqueID", "CustomName", "CustomNameVisible", "NameTag",
		"Pos", "Motion", "Rotation", "Yaw", "Pitch", "FallDistance",
		"Fire", "Air", "HurtTime", "DeathTime", "Age", "Health",
		"PortalCooldown", "Variant", "MarkVariant", "SkinID",
		"OnGround", "Persistent", "IsAutonomous", "Invulnerable", "NaturalSpawn",
		"IsBaby", "IsGlobal", "IsSwimming", "IsGliding", "IsTamed", "IsAngry",
		"IsTrusting", "LootDropped", "Color", "Color2", "Sitting", "Chested",
		"Saddled", "Sheared", "IsOrphaned", "IsOutOfControl", "IsIllagerCaptain",
		"Tags", "Attributes", "Armor", "Mainhand", "Offhand", "ChestItems",
		"Items", "Inventory", "EnderChestInventory",
		"Name", "Base", "Current", "Max", "Min", "DefaultMax", "DefaultMin", "Modifiers",
		"Count", "Damage", "Slot", "WasPickedUp", "tag", "display", "Lore",
		"ench", "id", "lvl", "Block", "name", "states", "version",
		"isMovable", "Findable", "RepairCost", "Unbreakable",
		"OwnerNew", "TargetID", "LeasherID", "LastDimensionId", "Dead",
		"LinksTag", "definitions", "Item", "PickupDelay", "Facing",
		"TileX", "TileY", "TileZ", "BurnTime", "CookTime", "StoredXPInt",
		"FrontText", "BackText", "Text", "TextOwner", "IgnoreLighting",
		"PersistFormatting", "SignTextColor", "HideGlowOutline",
		"adamant:state", "adamant:ecs", "adamant:ench", "adamant:java",
		"SpawnReason", "UUID", "VehicleUUID", "BlockEntityVersion",
		"data", "DataVersion", "Level", "Entities", "TileEntities",
		"Sections", "Palette", "Properties",
		"UUIDBits", "ChunkRefs", "SeedHistory", "EmptyList",
		"xPos", "zPos", "yPos", "Status", "InhabitedTime",
	}
	for _, s := range commonKeys {
		idx := staticHashStr(s) >> (32 - staticKeyTableBits)
		for staticKeyTable[idx] != "" {
			idx = (idx + 1) & staticKeyTableMask
		}
		staticKeyTable[idx] = s
	}

	commonVals := [...]string{
		"minecraft:health", "minecraft:movement", "minecraft:follow_range",
		"minecraft:attack_damage", "minecraft:knockback_resistance",
		"minecraft:underwater_movement", "minecraft:lava_movement",
		"minecraft:absorption", "minecraft:luck",
		"minecraft:player.hunger", "minecraft:player.saturation",
		"minecraft:player.exhaustion", "minecraft:player.level",
		"minecraft:player.experience",
		"minecraft:villager_v2", "minecraft:zombie", "minecraft:skeleton",
		"minecraft:creeper", "minecraft:spider", "minecraft:item",
		"minecraft:cow", "minecraft:pig", "minecraft:sheep", "minecraft:chicken",
		"Chest", "Furnace", "BlastFurnace", "Smoker", "Sign", "HangingSign",
		"Barrel", "Hopper", "Dispenser", "Dropper", "BrewingStand",
		"EnchantTable", "EnderChest", "ShulkerBox", "Skull", "Banner",
		"Bed", "Beacon", "Campfire", "Lectern", "Jukebox", "FlowerPot",
		"ItemFrame", "GlowItemFrame", "MobSpawner", "Bell", "DecoratedPot",
		"minecraft:air", "minecraft:stone", "minecraft:dirt",
		"minecraft:grass_block", "minecraft:cobblestone", "minecraft:oak_planks",
		"minecraft:torch", "minecraft:iron_ingot", "minecraft:enchanted_book",
		"minecraft:diamond_sword", "minecraft:diamond_chestplate",
	}
	for _, s := range commonVals {
		idx := staticHashStr(s) >> (32 - staticValTableBits)
		for staticValTable[idx] != "" {
			idx = (idx + 1) & staticValTableMask
		}
		staticValTable[idx] = s
	}
}

func staticHashBytes(b []byte) uint32 {
	n := len(b)
	return (uint32(b[0]) | uint32(b[n-1])<<8 | uint32(b[n>>1])<<16 | uint32(n)<<24) * 0x9e3779b1
}

func staticHashStr(s string) uint32 {
	n := len(s)
	return (uint32(s[0]) | uint32(s[n-1])<<8 | uint32(s[n>>1])<<16 | uint32(n)<<24) * 0x9e3779b1
}

func lookupStaticKey(b []byte) (string, bool) {
	n := len(b)
	idx := staticHashBytes(b) >> (32 - staticKeyTableBits)
	for {
		s := staticKeyTable[idx]
		if s == "" {
			return "", false
		}
		if len(s) == n && s == string(b) {
			return s, true
		}
		idx = (idx + 1) & staticKeyTableMask
	}
}

func lookupStaticVal(b []byte) (string, bool) {
	n := len(b)
	idx := staticHashBytes(b) >> (32 - staticValTableBits)
	for {
		s := staticValTable[idx]
		if s == "" {
			return "", false
		}
		if len(s) == n && s == string(b) {
			return s, true
		}
		idx = (idx + 1) & staticValTableMask
	}
}
