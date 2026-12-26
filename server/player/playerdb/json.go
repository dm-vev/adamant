package playerdb

import (
	"fmt"
	"math"
	"time"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func fromJson(d jsonData, lookupWorld func(world.Dimension) *world.World, fallbackID uuid.UUID) (player.Config, *world.World) {
	dim, _ := world.DimensionByID(int(d.Dimension))
	mode, _ := world.GameModeByID(int(d.GameMode))
	w := lookupWorld(dim)
	var br world.BlockRegistry = world.DefaultBlockRegistry
	if w != nil {
		br = w.BlockRegistry()
	}
	playerID := fallbackID
	if d.UUID != "" {
		parsed, err := uuid.Parse(d.UUID)
		if err == nil {
			playerID = parsed
		}
	}
	respawnDimension, _ := world.DimensionByID(int(d.RespawnDimension))
	extraState := d.ExtraState
	if len(extraState) == 0 {
		extraState = d.LegacyExtraState
	}
	maxHealth := d.MaxHealth
	if math.IsNaN(maxHealth) || math.IsInf(maxHealth, 0) || maxHealth <= 0 {
		maxHealth = 0
	}
	health := d.Health
	if math.IsNaN(health) || math.IsInf(health, 0) || health < 0 {
		health = 0
	}
	exhaustion := d.ExhaustionLevel
	if math.IsNaN(exhaustion) || math.IsInf(exhaustion, 0) || exhaustion < 0 {
		exhaustion = 0
	}
	saturation := d.SaturationLevel
	if math.IsNaN(saturation) || math.IsInf(saturation, 0) || saturation < 0 {
		saturation = 0
	}
	fallDistance := d.FallDistance
	if math.IsNaN(fallDistance) || math.IsInf(fallDistance, 0) || fallDistance < 0 {
		fallDistance = 0
	}
	conf := player.Config{
		// Fall back to the key UUID if the stored data is corrupted.
		UUID:                playerID,
		XUID:                d.XUID,
		Name:                d.Username,
		Position:            d.Position,
		Rotation:            cube.Rotation{d.Yaw, d.Pitch},
		Velocity:            d.Velocity,
		Health:              health,
		MaxHealth:           maxHealth,
		Food:                d.Hunger,
		FoodTick:            d.FoodTick,
		Exhaustion:          exhaustion,
		Saturation:          saturation,
		Experience:          max(0, d.Experience),
		AirSupply:           d.AirSupply,
		MaxAirSupply:        d.MaxAirSupply,
		EnchantmentSeed:     d.EnchantmentSeed,
		GameMode:            mode,
		Effects:             dataToEffects(d.Effects),
		FireTicks:           d.FireTicks,
		FallDistance:        fallDistance,
		Inventory:           inventory.New(36, nil),
		EnderChestInventory: inventory.New(27, nil),
		OffHand:             inventory.New(1, nil),
		Armour:              inventory.NewArmour(nil),
		UnlockedRecipes:     d.UnlockedRecipes,
		RaidOmenPosition:    d.RaidOmenPosition,
		HasRaidOmenPosition: d.HasRaidOmenPosition,
		ShoulderLeft:        d.ShoulderLeft,
		ShoulderRight:       d.ShoulderRight,
		ExtraState:          world.CloneNativeEntityNBT(extraState),
		Components:          decodeComponentsNBT(d.ComponentsNBT),
		RespawnDimension:    respawnDimension,
		RespawnPosition:     d.RespawnPosition,
		RespawnRotation:     cube.Rotation{d.RespawnYaw, d.RespawnPitch},
		HasRespawnPoint:     d.HasRespawnPoint,
	}
	echest := make([]item.Stack, 27)
	decodeItems(d.EnderChestInventory, echest, br)
	invData := dataToInv(d.Inventory, br)

	for slot, stack := range invData.Items {
		_ = conf.Inventory.SetItem(slot, stack)
	}
	_ = conf.OffHand.SetItem(0, invData.OffHand)
	conf.Armour.Set(invData.Helmet, invData.Chestplate, invData.Leggings, invData.Boots)
	if invData.MainHandSlot > 8 {
		// Corrupted data can carry invalid hotbar slots; default to the first slot.
		conf.HeldSlot = 0
	} else {
		conf.HeldSlot = int(invData.MainHandSlot)
	}

	for slot, stack := range echest {
		_ = conf.EnderChestInventory.SetItem(slot, stack)
	}
	return conf, w
}

func finiteFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func finiteVec3(v mgl64.Vec3) mgl64.Vec3 {
	return mgl64.Vec3{finiteFloat(v[0]), finiteFloat(v[1]), finiteFloat(v[2])}
}

func toJson(d player.Config, w *world.World) (jsonData, error) {
	dim, _ := world.DimensionID(w.Dimension())
	respawnDimension := d.RespawnDimension
	if respawnDimension == nil {
		respawnDimension = world.Overworld
	}
	respawnDim, _ := world.DimensionID(respawnDimension)
	mode, _ := world.GameModeID(d.GameMode)
	offHand, _ := d.OffHand.Item(0)
	heldSlot := d.HeldSlot
	if heldSlot < 0 || heldSlot > 8 {
		// Keep persisted data within hotbar bounds even if the config was invalid.
		heldSlot = 0
	}
	inv, err := invToData(InventoryData{
		Items:        d.Inventory.Slots(),
		Boots:        d.Armour.Boots(),
		Leggings:     d.Armour.Leggings(),
		Chestplate:   d.Armour.Chestplate(),
		Helmet:       d.Armour.Helmet(),
		OffHand:      offHand,
		MainHandSlot: uint32(heldSlot),
	})
	if err != nil {
		return jsonData{}, fmt.Errorf("encode inventory: %w", err)
	}
	echest, err := encodeItems(d.EnderChestInventory.Slots())
	if err != nil {
		return jsonData{}, fmt.Errorf("encode ender chest: %w", err)
	}
	componentsNBT, err := encodeComponentsNBT(d.Components)
	if err != nil {
		return jsonData{}, err
	}
	return jsonData{
		UUID:                d.UUID.String(),
		XUID:                d.XUID,
		Username:            d.Name,
		Position:            finiteVec3(d.Position),
		Velocity:            finiteVec3(d.Velocity),
		Yaw:                 finiteFloat(d.Rotation.Yaw()),
		Pitch:               finiteFloat(d.Rotation.Pitch()),
		Health:              finiteFloat(d.Health),
		MaxHealth:           finiteFloat(d.MaxHealth),
		Hunger:              d.Food,
		FoodTick:            d.FoodTick,
		ExhaustionLevel:     finiteFloat(d.Exhaustion),
		SaturationLevel:     finiteFloat(d.Saturation),
		Experience:          d.Experience,
		AirSupply:           d.AirSupply,
		MaxAirSupply:        d.MaxAirSupply,
		EnchantmentSeed:     d.EnchantmentSeed,
		GameMode:            uint8(mode),
		Effects:             effectsToData(d.Effects),
		FireTicks:           d.FireTicks,
		FallDistance:        finiteFloat(d.FallDistance),
		Inventory:           inv,
		EnderChestInventory: echest,
		Dimension:           int32(dim),
		UnlockedRecipes:     d.UnlockedRecipes,
		RaidOmenPosition:    d.RaidOmenPosition,
		HasRaidOmenPosition: d.HasRaidOmenPosition,
		ShoulderLeft:        d.ShoulderLeft,
		ShoulderRight:       d.ShoulderRight,
		ExtraState:          world.CloneNativeEntityNBT(d.ExtraState),
		ComponentsNBT:       componentsNBT,
		RespawnDimension:    int32(respawnDim),
		RespawnPosition:     d.RespawnPosition,
		RespawnYaw:          finiteFloat(d.RespawnRotation.Yaw()),
		RespawnPitch:        finiteFloat(d.RespawnRotation.Pitch()),
		HasRespawnPoint:     d.HasRespawnPoint,
	}, nil
}

type jsonData struct {
	UUID                             string
	XUID                             string
	Username                         string
	Position, Velocity               mgl64.Vec3
	Yaw, Pitch                       float64
	Health, MaxHealth                float64
	Hunger                           int
	FoodTick                         int
	ExhaustionLevel, SaturationLevel float64
	EnchantmentSeed                  int64
	Experience                       int
	AirSupply, MaxAirSupply          int
	GameMode                         uint8
	Inventory                        jsonInventoryData
	EnderChestInventory              []jsonSlot
	Effects                          []jsonEffect
	FireTicks                        int64
	FallDistance                     float64
	Dimension                        int32
	UnlockedRecipes                  []string
	RaidOmenPosition                 cube.Pos
	HasRaidOmenPosition              bool
	ShoulderLeft                     map[string]any
	ShoulderRight                    map[string]any
	ExtraState                       map[string]any `json:"adamant:state,omitempty"`
	LegacyExtraState                 map[string]any `json:"adamant:java,omitempty"`
	ComponentsNBT                    []byte         `json:"adamant:components_nbt,omitempty"`
	RespawnDimension                 int32
	RespawnPosition                  cube.Pos
	RespawnYaw, RespawnPitch         float64
	HasRespawnPoint                  bool
}

type jsonInventoryData struct {
	Items        []jsonSlot
	Boots        []byte
	Leggings     []byte
	Chestplate   []byte
	Helmet       []byte
	OffHand      []byte
	MainHandSlot uint32
}

type jsonSlot struct {
	Item []byte
	Slot int
}

type jsonEffect struct {
	ID              int
	Level           int
	Duration        time.Duration
	Ambient         bool
	ParticlesHidden bool
	Infinite        bool
}

func encodeComponentsNBT(m map[string]any) ([]byte, error) {
	if len(m) == 0 {
		return nil, nil
	}
	b, err := nbt.MarshalEncoding(m, nbt.LittleEndian)
	if err != nil {
		return nil, fmt.Errorf("encode components nbt: %w", err)
	}
	return b, nil
}

func decodeComponentsNBT(b []byte) map[string]any {
	if len(b) == 0 {
		return nil
	}
	var m map[string]any
	if err := nbt.UnmarshalEncoding(b, &m, nbt.LittleEndian); err != nil {
		return nil
	}
	return m
}
