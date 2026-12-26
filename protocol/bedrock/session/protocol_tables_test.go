package session

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/protocol/bedrock/internal/versions"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
)

// TestTablesOf2193 checks the tables of the clients of 2193, now that the
// game holds the blocks of 2259: the states of redstone wire, fire and
// chorus plants hash without their connections, and are read back as those
// connected to no side; the three blocks 2193 lacks hash as their
// fallbacks, read back as those; every other state hashes as the game's;
// the items take 2193's runtime IDs; the entities and biomes are those of
// 2193. Their payloads of columns are kept in the cache of the key of 2193,
// as are 2225's in its key's, while those of 2259, the model, are kept in
// the column's own.
func TestTablesOf2193(t *testing.T) {
	br := world.DefaultBlockRegistry
	p2225, _ := versions.ByNumber(2225)
	old, mid, now := tablesOf(oldProtocol(), br), tablesOf(p2225, br), tablesOf(versions.Model(), br)
	game, h := now.hashes(), old.hashes()
	_ = mid.hashes()
	if game != hashesOf(br) || h == game || old.slot.Load() == nil || mid.slot.Load() == nil || now.slot.Load() != nil {
		t.Fatal("the tables of 2193 are the game's, or 2259's do not keep the column's own cache")
	}
	changed := map[string]int{}
	scratch := []byte(nil)
	for i := range br.BlockCount() {
		rid := uint32(i)
		name, props, _ := br.RuntimeIDToState(rid)
		want, wantName := map[string]any{}, name
		for k, v := range props {
			if (!strings.HasPrefix(k, "minecraft:connection_") && !strings.HasPrefix(k, "redstone_") || k == "redstone_signal") && k != "locked" && k != "bottom" {
				want[k] = v
			}
		}
		switch name {
		case "minecraft:redstone_wire", "minecraft:fire", "minecraft:chorus_plant",
			"minecraft:powered_repeater", "minecraft:unpowered_repeater", "minecraft:scaffolding":
		case "minecraft:ice_crystal":
			wantName, want = "minecraft:blue_ice", map[string]any{}
		case "minecraft:icicle":
			wantName, want = "minecraft:pointed_dripstone", map[string]any{"dripstone_thickness": "tip", "hanging": uint8(1)}
		case "minecraft:brittle_ice":
			wantName, want = "minecraft:ice", map[string]any{}
		case "minecraft:calcite_double_slab":
			wantName, want = "minecraft:diorite_double_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:calcite_pillar":
			wantName, want = "minecraft:calcite", map[string]any{}
		case "minecraft:calcite_slab":
			wantName, want = "minecraft:diorite_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:calcite_stairs":
			wantName, want = "minecraft:diorite_stairs", map[string]any{"minecraft:corner": "none", "upside_down_bit": uint8(0), "weirdo_direction": int32(0)}
		case "minecraft:calcite_wall":
			wantName, want = "minecraft:diorite_wall", map[string]any{"wall_connection_type_east": "none", "wall_connection_type_north": "none", "wall_connection_type_south": "none", "wall_connection_type_west": "none", "wall_post_bit": uint8(0)}
		case "minecraft:chiseled_packed_ice":
			wantName, want = "minecraft:packed_ice", map[string]any{}
		case "minecraft:chiseled_soulshale":
			wantName, want = "minecraft:chiseled_tuff", map[string]any{}
		case "minecraft:packed_ice_brick_double_slab":
			wantName, want = "minecraft:prismarine_double_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:packed_ice_brick_slab":
			wantName, want = "minecraft:prismarine_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:packed_ice_brick_stairs":
			wantName, want = "minecraft:prismarine_bricks_stairs", map[string]any{"minecraft:corner": "none", "upside_down_bit": uint8(0), "weirdo_direction": int32(0)}
		case "minecraft:packed_ice_brick_wall":
			wantName, want = "minecraft:prismarine_wall", map[string]any{"wall_connection_type_east": "none", "wall_connection_type_north": "none", "wall_connection_type_south": "none", "wall_connection_type_west": "none", "wall_post_bit": uint8(0)}
		case "minecraft:packed_ice_bricks":
			wantName, want = "minecraft:packed_ice", map[string]any{}
		case "minecraft:polished_calcite":
			wantName, want = "minecraft:polished_diorite", map[string]any{}
		case "minecraft:polished_calcite_brick_double_slab":
			wantName, want = "minecraft:diorite_double_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:polished_calcite_brick_slab":
			wantName, want = "minecraft:diorite_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:polished_calcite_brick_stairs":
			wantName, want = "minecraft:diorite_stairs", map[string]any{"minecraft:corner": "none", "upside_down_bit": uint8(0), "weirdo_direction": int32(0)}
		case "minecraft:polished_calcite_brick_wall":
			wantName, want = "minecraft:diorite_wall", map[string]any{"wall_connection_type_east": "none", "wall_connection_type_north": "none", "wall_connection_type_south": "none", "wall_connection_type_west": "none", "wall_post_bit": uint8(0)}
		case "minecraft:polished_calcite_bricks":
			wantName, want = "minecraft:polished_diorite", map[string]any{}
		case "minecraft:polished_calcite_double_slab":
			wantName, want = "minecraft:polished_diorite_double_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:polished_calcite_slab":
			wantName, want = "minecraft:polished_diorite_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:polished_calcite_stairs":
			wantName, want = "minecraft:polished_diorite_stairs", map[string]any{"minecraft:corner": "none", "upside_down_bit": uint8(0), "weirdo_direction": int32(0)}
		case "minecraft:polished_calcite_wall":
			wantName, want = "minecraft:diorite_wall", map[string]any{"wall_connection_type_east": "none", "wall_connection_type_north": "none", "wall_connection_type_south": "none", "wall_connection_type_west": "none", "wall_post_bit": uint8(0)}
		case "minecraft:snow_brick_double_slab":
			wantName, want = "minecraft:diorite_double_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:snow_brick_slab":
			wantName, want = "minecraft:diorite_slab", map[string]any{"minecraft:vertical_half": "bottom"}
		case "minecraft:snow_brick_stairs":
			wantName, want = "minecraft:diorite_stairs", map[string]any{"minecraft:corner": "none", "upside_down_bit": uint8(0), "weirdo_direction": int32(0)}
		case "minecraft:snow_brick_wall":
			wantName, want = "minecraft:diorite_wall", map[string]any{"wall_connection_type_east": "none", "wall_connection_type_north": "none", "wall_connection_type_south": "none", "wall_connection_type_west": "none", "wall_post_bit": uint8(0)}
		case "minecraft:snow_bricks":
			wantName, want = "minecraft:snow", map[string]any{}
		default:
			wantRID, _ := game.hashToRuntimeID(game.hash[rid])
			if h.hash[rid] != game.hash[rid] {
				t.Fatalf("%s %v hashes otherwise in 2193", name, props)
			}
			if back, ok := h.hashToRuntimeID(h.hash[rid]); !ok || back != wantRID {
				t.Fatalf("%s %v: hash %d is runtime ID %d, %v, want %d", name, props, h.hash[rid], back, ok, wantRID)
			}
			continue
		}
		changed[name]++
		var hash uint32
		if hash, scratch = networkBlockHash(wantName, want, scratch); hash != h.hash[rid] {
			t.Errorf("%s %v hashes as no state of 2193", name, props)
		}
		backRID, _ := h.hashToRuntimeID(h.hash[rid])
		backName, backProps, _ := br.RuntimeIDToState(backRID)
		if backName != wantName && backName != name {
			t.Errorf("%s %v is read back as %s %v", name, props, backName, backProps)
		}
		for k, v := range backProps {
			if strings.HasPrefix(k, "minecraft:connection_") && v != uint8(0) || strings.HasPrefix(k, "redstone_") && k != "redstone_signal" && v != "none" {
				t.Errorf("%s %v is read back connected, as %v", name, props, backProps)
			}
		}
	}
	for _, req := range []string{"minecraft:chorus_plant", "minecraft:fire", "minecraft:redstone_wire", "minecraft:ice_crystal", "minecraft:icicle", "minecraft:brittle_ice", "minecraft:powered_repeater", "minecraft:unpowered_repeater", "minecraft:scaffolding"} {
		if changed[req] == 0 {
			t.Errorf("2193 did not remap %s", req)
		}
	}
	for _, it := range []world.Item{item.Apple{}, item.Bundle{}, block.Stone{}} {
		a, _, okA := old.itemRuntimeID(it)
		b, _, okB := mid.itemRuntimeID(it)
		_, isBlock := it.(world.Block)
		if !okA || !okB || isBlock && a != b || !isBlock && b != a+1 {
			t.Errorf("%T is %d in 2193, %d in 2225", it, a, b)
		}
	}
	ids := []string{"minecraft:zombie", "minecraft:pig", "minecraft:frostbite", "adamant:custom"}
	if got := mid.entities(ids); !slices.Equal(got, []string{"minecraft:zombie", "minecraft:pig", "adamant:custom"}) {
		t.Errorf("entities of 2225 %v", got)
	}
	if got := now.entities(ids); !slices.Equal(got, ids) {
		t.Errorf("entities of 2259 %v", got)
	}
	if got := now.entities([]string{"minecraft:not_an_entity", "minecraft:pig"}); !slices.Equal(got, []string{"minecraft:pig"}) {
		t.Errorf("a vanilla entity 2259 does not know is told: %v", got)
	}
	a, _ := old.biomes()
	b, _ := mid.biomes()
	c, _ := now.biomes()
	if len(a) == 0 || len(a) != len(b) || len(c) < len(b) {
		t.Errorf("%d biomes of 2193, %d of 2225, %d of 2259", len(a), len(b), len(c))
	}
}

// TestChunksOf2193 encodes a sub-chunk of redstone wire connected to the
// north for the clients of each protocol: each hashes it as its protocol
// names it, and keeps the payload in its cache, the model's the column's
// own.
func TestChunksOf2193(t *testing.T) {
	br := world.DefaultBlockRegistry
	wire := br.BlockRuntimeID(block.RedstoneWire{Power: 3, North: block.SideWireConnection()})
	c := chunk.New(br, cube.Range{0, 255})
	c.SetBlock(0, 0, 0, 0, wire)
	col := &world.Column{Chunk: c}
	p2225, _ := versions.ByNumber(2225)
	old, mid, now := tablesOf(oldProtocol(), br), tablesOf(p2225, br), tablesOf(versions.Model(), br)
	a, b, m := old.networkSubChunkPayload(col, 0), now.networkSubChunkPayload(col, 0), mid.networkSubChunkPayload(col, 0)
	if string(a) == string(b) || string(m) != string(b) {
		t.Fatal("the redstone wire of 2193 and 2225/2259 do not encode as expected")
	}
	if cached, _ := col.Cache(nil).CachedNetworkSubChunkPayload(0); string(cached) != string(b) {
		t.Fatal("the column's own cache does not hold 2259's sub-chunk")
	}
	if cached, _ := col.Cache(mid.slot.Load()).CachedNetworkSubChunkPayload(0); string(cached) != string(m) {
		t.Fatal("the cache of 2225's key does not hold its sub-chunk")
	}
	if cached, _ := col.Cache(old.slot.Load()).CachedNetworkSubChunkPayload(0); string(cached) != string(a) {
		t.Fatal("the cache of 2193's key does not hold its sub-chunk")
	}
	if again := old.networkSubChunkPayload(col, 0); &again[0] != &a[0] {
		t.Fatal("2193 encoded its sub-chunk again")
	}
}

// TestBrittleIceOf2193 checks that brittle ice of 1.26.70 reaches the clients
// of 2193 and 2225, which lack it, as ice: the hash of its block and the
// runtime ID of its item are ice's, while 2259's clients know its own; and the
// registry enums of commands leave it out for 2193 and 2225.
func TestBrittleIceOf2193(t *testing.T) {
	br := world.DefaultBlockRegistry
	p2225, _ := versions.ByNumber(2225)
	old, mid, now := tablesOf(oldProtocol(), br), tablesOf(p2225, br), tablesOf(versions.Model(), br)
	brittle, ice := block.BrittleIce{Age: 2}, block.Ice{}
	if a, b := old.blockID(brittle), old.blockID(ice); a != b {
		t.Errorf("2193 hashes brittle ice as %d, ice as %d", a, b)
	}
	if a, b := mid.blockID(brittle), mid.blockID(ice); a != b {
		t.Errorf("2225 hashes brittle ice as %d, ice as %d", a, b)
	}
	if now.blockID(brittle) == now.blockID(ice) {
		t.Error("2259 hashes brittle ice as ice")
	}
	ridA, _, okA := old.itemRuntimeID(brittle)
	ridB, _, okB := old.itemRuntimeID(ice)
	if !okA || !okB || ridA != ridB {
		t.Errorf("2193 knows brittle ice item as %d (%v), ice as %d (%v)", ridA, okA, ridB, okB)
	}
	ridMidA, _, okMidA := mid.itemRuntimeID(brittle)
	ridMidB, _, okMidB := mid.itemRuntimeID(ice)
	if !okMidA || !okMidB || ridMidA != ridMidB {
		t.Errorf("2225 knows brittle ice item as %d (%v), ice as %d (%v)", ridMidA, okMidA, ridMidB, okMidB)
	}
	if ridNowIce, _, okNowIce := now.itemRuntimeID(ice); !okNowIce {
		t.Error("2259 does not know the ice item")
	} else if rid, _, ok := now.itemRuntimeID(brittle); !ok || rid == ridNowIce {
		t.Errorf("2259 knows brittle ice item as %d (%v)", rid, ok)
	}
	for _, tc := range []struct {
		tables *wireTables
		want   bool
	}{{old, false}, {mid, false}, {now, true}} {
		pk := &mc.AvailableCommandsPacket{
			EnumValues: []string{"stone", "brittle_ice", "minecraft:brittle_ice", "apple"},
			Enums: []mc.CommandEnum{
				{Type: "Block", ValueIndices: []uint32{0, 1, 2}},
				{Type: "Item", ValueIndices: []uint32{3, 1, 2}},
			},
			Constraints: []mc.CommandEnumConstraint{{EnumValueIndex: 2, EnumIndex: 0}, {EnumValueIndex: 3, EnumIndex: 1}},
		}
		tc.tables.dropUnknownEnumOptions(pk)
		listed := slices.Contains(pk.EnumValues, "brittle_ice")
		if listed != tc.want {
			t.Errorf("protocol %d lists brittle_ice: %v, want %v", tc.tables.proto.Number, listed, tc.want)
		}
		if !tc.want {
			if fmt.Sprint(pk.EnumValues, pk.Enums, pk.Constraints) != "[stone apple] [{Block [0]} {Item [1]}] [{1 1 []}]" {
				t.Errorf("%d's enums are %v %v %v", tc.tables.proto.Number, pk.EnumValues, pk.Enums, pk.Constraints)
			}
		}
	}
}
