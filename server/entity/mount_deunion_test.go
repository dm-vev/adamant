package entity

import (
	"testing"
	"unsafe"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
)

func TestMountDeunionSize(t *testing.T) {
	// Measured with unsafe.Sizeof(mountBehaviour{}) at b9121aad on linux/amd64.
	const legacySize = 3192
	for _, tc := range []struct {
		name string
		size uintptr
	}{
		{"equineBehaviour", unsafe.Sizeof(equineBehaviour{})},
		{"llamaBehaviour", unsafe.Sizeof(llamaBehaviour{})},
		{"camelBehaviour", unsafe.Sizeof(camelBehaviour{})},
	} {
		if tc.size >= legacySize {
			t.Errorf("%s uses %d bytes, want fewer than %d", tc.name, tc.size, legacySize)
		}
	}
}

// roundTripMountNBT exercises the binary codec as well as the species codec.
// Return the wire state too so that write-only and optional tags can be checked.
func roundTripMountNBT(t *testing.T, typ *mountType, before mountData) (mountData, map[string]any) {
	t.Helper()
	raw, err := nbt.Marshal(typ.EncodeNBT(&world.EntityData{Data: before}))
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := nbt.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	state, ok := wire["adamant:state"].(map[string]any)
	if !ok {
		t.Fatal("missing adamant:state compound")
	}
	var after world.EntityData
	typ.DecodeNBT(wire, &after)
	return after.Data.(mountData), state
}

func TestMountDeunionNBT(t *testing.T) {
	// Carpet is a block item, so its NBT decoder needs the block state registry.
	world.DefaultBlockRegistry.Finalize()
	t.Run("Horse", func(t *testing.T) {
		cfg := defaultMountConfig(mountHorse)
		cfg.Variant = 4 | 2<<8
		b := cfg.New().(*equineBehaviour)
		b.armor = item.NewStack(item.IronHorseArmour{}, 1)
		decoded, _ := roundTripMountNBT(t, horseType, b)
		got := decoded.(*equineBehaviour)
		if got.variant != cfg.Variant || !got.armor.Equal(b.armor) {
			t.Errorf("variant=%#x armour=%v, want %#x and iron horse armour", got.variant, got.armor, cfg.Variant)
		}
	})

	t.Run("Donkey", func(t *testing.T) {
		cfg := defaultMountConfig(mountDonkey)
		cfg.Chested = true
		b := cfg.New().(*equineBehaviour)
		b.chestItems = make([]item.Stack, b.chestSize())
		b.chestItems[0] = item.NewStack(item.Diamond{}, 3)
		b.chestItems[14] = item.NewStack(item.Stick{}, 7).WithCustomName("Trail marker")
		decoded, _ := roundTripMountNBT(t, donkeyType, b)
		got := decoded.(*equineBehaviour)
		if !got.chested || len(got.chestItems) != len(b.chestItems) {
			t.Fatalf("chested=%t slots=%d, want a 15-slot chest", got.chested, len(got.chestItems))
		}
		for i, want := range b.chestItems {
			if !got.chestItems[i].Equal(want) {
				t.Errorf("slot %d = %v, want %v", i, got.chestItems[i], want)
			}
		}
	})

	t.Run("SkeletonHorse", func(t *testing.T) {
		cfg := defaultMountConfig(mountSkeletonHorse)
		cfg.SkeletonTrap = true
		b := cfg.New().(*equineBehaviour)
		b.trapTime = 1234
		decoded, _ := roundTripMountNBT(t, skeletonHorseType, b)
		got := decoded.(*equineBehaviour)
		if !got.trap || got.trapTime != b.trapTime {
			t.Errorf("trap=%t elapsed=%d, want active trap at tick %d", got.trap, got.trapTime, b.trapTime)
		}
	})

	for _, tc := range []struct {
		name            string
		kind            uint8
		typ             *mountType
		strength, delay int
	}{
		{"Llama", mountLlama, llamaType, 3, 0},
		{"TraderLlama", mountTraderLlama, traderLlamaType, 5, 23456},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaultMountConfig(tc.kind)
			cfg.Strength = tc.strength
			b := cfg.New().(*llamaBehaviour)
			b.carpet = item.NewStack(block.Carpet{Colour: item.ColourRed()}, 1)
			b.traderDespawn = tc.delay
			decoded, state := roundTripMountNBT(t, tc.typ, b)
			got := decoded.(*llamaBehaviour)
			if int(got.strength) != tc.strength || !got.carpet.Equal(b.carpet) {
				t.Errorf("strength=%d carpet=%v, want %d and red carpet", got.strength, got.carpet, tc.strength)
			}
			_, hasDelay := state["DespawnDelay"]
			if hasDelay != (tc.kind == mountTraderLlama) || got.traderDespawn != tc.delay {
				t.Errorf("DespawnDelay present=%t decoded=%d, want trader-only tag and delay %d", hasDelay, got.traderDespawn, tc.delay)
			}
		})
	}

	for _, tc := range []struct {
		name string
		kind uint8
		typ  *mountType
	}{
		{"Camel", mountCamel, camelType},
		{"CamelHusk", mountCamelHusk, camelHuskType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := defaultMountConfig(tc.kind).New().(*camelBehaviour)
			b.sitting, b.lastPoseTick, b.dashCooldown = true, -812, 31
			decoded, state := roundTripMountNBT(t, tc.typ, b)
			got := decoded.(*camelBehaviour)
			if !got.sitting || got.lastPoseTick != b.lastPoseTick {
				t.Errorf("sitting=%t last pose tick=%d, want seated at %d", got.sitting, got.lastPoseTick, b.lastPoseTick)
			}
			// Legacy saves record the cooldown, but loading always resets it.
			if state["DashCooldown"] != int32(31) || got.dashCooldown != 0 {
				t.Errorf("dash cooldown on wire=%v decoded=%d, want 31 and 0", state["DashCooldown"], got.dashCooldown)
			}
		})
	}
}

func BenchmarkMountSpawn(b *testing.B) {
	for _, tc := range []struct {
		name  string
		spawn func(world.EntitySpawnOpts) *world.EntityHandle
	}{
		{"Horse", NewHorse},
		{"Donkey", NewDonkey},
		{"Llama", NewLlama},
		{"TraderLlama", NewTraderLlama},
		{"Camel", NewCamel},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				tc.spawn(world.EntitySpawnOpts{})
			}
		})
	}
}
