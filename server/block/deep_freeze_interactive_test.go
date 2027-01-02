package block

import (
	"bytes"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/dm-vev/adamant/net/nbt"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/enchantment"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/klauspost/compress/zstd"
)

func deepFreezeStateKey(name string, props map[string]any) string {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := name
	for _, k := range keys {
		v := props[k]
		if b, ok := v.(bool); ok {
			if b {
				v = uint8(1)
			} else {
				v = uint8(0)
			}
		}
		out += fmt.Sprintf(" %s=%T(%v)", k, v, v)
	}
	return out
}

func readWorldBlockStatesNBT(t *testing.T, names map[string]bool) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "world", "block_states.nbt"))
	if err != nil {
		t.Fatalf("read block_states.nbt: %v", err)
	}
	dec := nbt.NewDecoder(bytes.NewBuffer(data))
	found := map[string]bool{}
	for {
		var s world.BlockState
		if err := dec.Decode(&s); err != nil {
			break
		}
		if names[s.Name] {
			found[deepFreezeStateKey(s.Name, s.Properties)] = true
		}
	}
	return found
}

func readV2259PaletteStates(t *testing.T, names map[string]bool) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "protocol", "bedrock", "internal", "bedrockdata", "testdata", "v2259", "palette.nbt.zst"))
	if err != nil {
		t.Fatalf("read v2259 palette.nbt.zst: %v", err)
	}
	zr, err := zstd.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("zstd reader: %v", err)
	}
	defer zr.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(zr); err != nil {
		t.Fatalf("decompress palette: %v", err)
	}
	var root map[string]any
	if err := nbt.UnmarshalEncoding(buf.Bytes(), &root, nbt.BigEndian); err != nil {
		t.Fatalf("decode palette: %v", err)
	}
	found := map[string]bool{}
	for _, entry := range root["blocks"].([]any) {
		m := entry.(map[string]any)
		name, _ := m["name"].(string)
		if names[name] {
			props, _ := m["states"].(map[string]any)
			found[deepFreezeStateKey(name, props)] = true
		}
	}
	return found
}

func TestDeepFreezeInteractiveRegistrationAndEncoding(t *testing.T) {
	t.Parallel()
	world.DefaultBlockRegistry.Finalize()

	nbtNames := map[string]bool{
		"minecraft:brittle_ice": true,
		"minecraft:icicle":      true,
		"minecraft:ice_crystal": true,
	}
	paletteNames := map[string]bool{
		"minecraft:brittle_ice": true,
		"minecraft:icicle":      true,
		"minecraft:ice_crystal": true,
	}
	inBlockStates := readWorldBlockStatesNBT(t, nbtNames)
	inV2259 := readV2259PaletteStates(t, paletteNames)

	if len(inBlockStates) != 30 {
		t.Fatalf("block_states.nbt brittle_ice+icicle+ice_crystal states = %d, want 30", len(inBlockStates))
	}
	if len(inV2259) != 30 {
		t.Fatalf("v2259 palette deep freeze interactive states = %d, want 30", len(inV2259))
	}

	blocks := append(append(allBrittleIce(), allIcicles()...), allIceCrystals()...)
	seen := map[string]bool{}
	for _, b := range blocks {
		name, props := b.EncodeBlock()
		key := deepFreezeStateKey(name, props)
		if seen[key] {
			t.Fatalf("duplicate encoded state: %s", key)
		}
		seen[key] = true
		if !inV2259[key] {
			t.Errorf("encoded state missing from v2259 palette: %s", key)
		}
		if nbtNames[name] && !inBlockStates[key] {
			t.Errorf("encoded state missing from block_states.nbt: %s", key)
		}

		rid, ok := world.DefaultBlockRegistry.StateToRuntimeID(name, maps.Clone(props))
		if !ok {
			t.Fatalf("StateToRuntimeID(%s) not found", key)
		}
		got, ok := world.DefaultBlockRegistry.BlockByRuntimeID(rid)
		if !ok || got != b {
			t.Fatalf("BlockByRuntimeID(%d) = %#v, %v; want %#v", rid, got, ok, b)
		}
		if gotRID := world.DefaultBlockRegistry.BlockRuntimeID(b); gotRID != rid {
			t.Fatalf("BlockRuntimeID(%#v) = %d, want %d", b, gotRID, rid)
		}
	}
	if len(seen) != len(inV2259) {
		t.Fatalf("registered %d states, want %d", len(seen), len(inV2259))
	}

	if n, m := (BrittleIce{}).EncodeItem(); n != "minecraft:brittle_ice" || m != 0 {
		t.Fatalf("BrittleIce.EncodeItem() = %q, %d", n, m)
	}
	if n, m := (Icicle{}).EncodeItem(); n != "minecraft:icicle" || m != 0 {
		t.Fatalf("Icicle.EncodeItem() = %q, %d", n, m)
	}
	if n, m := (IceCrystal{}).EncodeItem(); n != "minecraft:ice_crystal" || m != 0 {
		t.Fatalf("IceCrystal.EncodeItem() = %q, %d", n, m)
	}
}

type brittleIceTestEntityType struct{ id string }
type brittleIceTestEntity struct {
	h        *world.EntityHandle
	data     *world.EntityData
	sneaking bool
}

func (e brittleIceTestEntityType) Open(_ *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &brittleIceTestEntity{h: h, data: data}
}
func (e brittleIceTestEntityType) EncodeEntity() string { return e.id }
func (brittleIceTestEntityType) BBox(world.Entity) cube.BBox {
	return cube.Box(-0.3, 0, -0.3, 0.3, 1.8, 0.3)
}
func (brittleIceTestEntityType) DecodeNBT(map[string]any, *world.EntityData) {}
func (brittleIceTestEntityType) EncodeNBT(*world.EntityData) map[string]any  { return nil }
func (e *brittleIceTestEntity) H() *world.EntityHandle                       { return e.h }
func (e *brittleIceTestEntity) Position() mgl64.Vec3                         { return e.data.Pos }
func (e *brittleIceTestEntity) Rotation() cube.Rotation                      { return e.data.Rot }
func (e *brittleIceTestEntity) Sneaking() bool                               { return e.sneaking }
func (e *brittleIceTestEntity) Close() error                                 { return nil }

func TestBrittleIceCracksAndShatters(t *testing.T) {
	t.Parallel()
	playerType := brittleIceTestEntityType{id: "minecraft:player"}
	strayType := brittleIceTestEntityType{id: "minecraft:stray"}
	frostbiteType := brittleIceTestEntityType{id: "minecraft:frostbite"}
	itemType := brittleIceTestEntityType{id: "minecraft:item"}
	reg := world.EntityRegistryConfig{}.New([]world.EntityType{playerType, strayType, frostbiteType, itemType})
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: reg}.New()
	t.Cleanup(func() { _ = w.Close() })
	r := rand.New(rand.NewPCG(1, 2))
	pos := cube.Pos{0, 10, 0}
	adjPos := pos.Side(cube.FaceEast)

	// Without an entity standing on top, ScheduledTick does not crack.
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, BrittleIce{}, nil)
		tx.Block(pos).(BrittleIce).ScheduledTick(pos, tx, r)
		if got := tx.Block(pos); got != (BrittleIce{Age: 0}) {
			t.Fatalf("empty ScheduledTick cracked brittle ice to %#v, want Age 0", got)
		}
	})

	// With a player standing on top, ScheduledTick cracks through 3 and shatters,
	// propagating crack damage to horizontally adjacent brittle ice.
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, BrittleIce{}, nil)
		tx.SetBlock(adjPos, BrittleIce{Age: 0}, nil)
		_ = tx.AddEntity(world.EntitySpawnOpts{Position: pos.Vec3().Add(mgl64.Vec3{0.5, 1, 0.5})}.New(playerType, dispenserTestEntityConfig{}))
		for age := 0; age < 3; age++ {
			cur := tx.Block(pos).(BrittleIce)
			cur.ScheduledTick(pos, tx, r)
			if got := tx.Block(pos); got != (BrittleIce{Age: age + 1}) {
				t.Fatalf("after scheduled tick at age %d: got %#v, want Age %d", age, got, age+1)
			}
		}
		tx.Block(pos).(BrittleIce).ScheduledTick(pos, tx, r)
		if got := tx.Block(pos); got != (Air{}) {
			t.Fatalf("after final scheduled tick: got %#v, want Air", got)
		}
		if got := tx.Block(adjPos); got != (BrittleIce{Age: 1}) {
			t.Fatalf("adjacent brittle ice after shatter: got %#v, want Age 1", got)
		}
	})

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, BrittleIce{}, nil)
		sneaker := newBouncingTestEntity(cube.Pos{}.Vec3(), true)
		BrittleIce{}.EntityStepOn(pos, tx, sneaker)
		if tx.HasScheduledBlockUpdate(pos, BrittleIce{}) {
			t.Fatal("sneaking entity scheduled brittle ice crack")
		}
		dist := 1.0
		BrittleIce{}.EntityLand(pos, tx, sneaker, &dist)
		if got := tx.Block(pos); got != (BrittleIce{Age: 0}) {
			t.Fatalf("sneaking entity land cracked brittle ice to %#v, want Age 0", got)
		}
		for _, typ := range []brittleIceTestEntityType{strayType, frostbiteType, itemType} {
			e := world.EntitySpawnOpts{}.New(typ, dispenserTestEntityConfig{})
			ent, _ := e.Entity(tx)
			BrittleIce{}.EntityStepOn(pos, tx, ent)
			if tx.HasScheduledBlockUpdate(pos, BrittleIce{}) {
				t.Fatalf("immune/non-weight entity %s scheduled crack", typ.id)
			}
			BrittleIce{}.EntityLand(pos, tx, ent, &dist)
			if got := tx.Block(pos); got != (BrittleIce{Age: 0}) {
				t.Fatalf("immune/non-weight entity %s land cracked to %#v, want Age 0", typ.id, got)
			}
		}

		walker := newBouncingTestEntity(cube.Pos{}.Vec3(), false)
		BrittleIce{}.EntityStepOn(pos, tx, walker)
		if !tx.HasScheduledBlockUpdate(pos, BrittleIce{}) {
			t.Fatal("walking entity did not schedule brittle ice crack")
		}
		for age := 0; age < 3; age++ {
			cur := tx.Block(pos).(BrittleIce)
			cur.EntityLand(pos, tx, walker, &dist)
			if got := tx.Block(pos); got != (BrittleIce{Age: age + 1}) {
				t.Fatalf("after land at age %d: got %#v, want Age %d", age, got, age+1)
			}
		}
		tx.Block(pos).(BrittleIce).EntityLand(pos, tx, walker, &dist)
		if got := tx.Block(pos); got != (Air{}) {
			t.Fatalf("after final land: got %#v, want Air", got)
		}
	})
}

func TestBrittleIceMeltingFrictionAndDrops(t *testing.T) {
	t.Parallel()
	if f := (BrittleIce{}).Friction(); f != 0.98 {
		t.Fatalf("BrittleIce.Friction() = %v, want 0.98", f)
	}
	pick := item.Pickaxe{Tier: item.ToolTierIron}
	silk := []item.Enchantment{item.NewEnchantment(enchantment.SilkTouch, 1)}
	if drops := (BrittleIce{Age: 2}).BreakInfo().Drops(pick, nil); len(drops) != 0 {
		t.Fatalf("non-silk-touch drops = %v, want empty", drops)
	}
	if drops := (BrittleIce{Age: 2}).BreakInfo().Drops(pick, silk); len(drops) != 1 || drops[0].Item() != (BrittleIce{}) {
		t.Fatalf("silk-touch drops = %v, want [BrittleIce{}]", drops)
	}
	if name, states := (BrittleIce{Age: 9}).EncodeBlock(); name != "minecraft:brittle_ice" || states["age"] != int32(3) {
		t.Fatalf("clamped EncodeBlock() = %q, %#v", name, states)
	}
	if name, states := (BrittleIce{Age: -2}).EncodeBlock(); name != "minecraft:brittle_ice" || states["age"] != int32(0) {
		t.Fatalf("negative clamped EncodeBlock() = %q, %#v", name, states)
	}

	w := newMultifaceTestWorld(t)
	pos := cube.Pos{0, 10, 0}
	r := rand.New(rand.NewPCG(7, 8))
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, BrittleIce{}, nil)
		tx.SetBlock(pos.Side(cube.FaceEast), Glowstone{}, nil)
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		BrittleIce{}.RandomTick(pos, tx, r)
		if got := tx.Block(pos); got != (Water{Depth: 8, Still: true}) {
			t.Fatalf("lit brittle ice melted into %#v, want still water", got)
		}
	})
}

func TestIcicleSupportThicknessAndMelting(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	ceiling, top, bottom := cube.Pos{0, 12, 0}, cube.Pos{0, 11, 0}, cube.Pos{0, 10, 0}
	r := rand.New(rand.NewPCG(9, 10))

	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(ceiling, PackedIce{}, nil)
		tx.SetBlock(top, Icicle{Hanging: true, Thickness: SpeleothemTip, Attached: false}, nil)
		tx.SetBlock(bottom, Icicle{Hanging: true, Thickness: SpeleothemTip, Attached: true}, nil)

		tx.Block(top).(Icicle).NeighbourUpdateTick(top, bottom, tx)
		gotTop := tx.Block(top).(Icicle)
		if gotTop.Thickness != SpeleothemFrustum || !gotTop.Attached {
			t.Fatalf("top icicle = %#v, want Frustum & Attached=true", gotTop)
		}
		tx.Block(bottom).(Icicle).NeighbourUpdateTick(bottom, top, tx)
		gotBottom := tx.Block(bottom).(Icicle)
		if gotBottom.Attached {
			t.Fatalf("lower icicle Attached = true, want false")
		}

		// Melting under light > 10 with solid ground below produces still water.
		meltPos := cube.Pos{4, 10, 0}
		tx.SetBlock(meltPos.Side(cube.FaceDown), Stone{}, nil)
		tx.SetBlock(meltPos, Icicle{Hanging: false, Thickness: SpeleothemTip, Attached: true}, nil)
		tx.SetBlock(meltPos.Side(cube.FaceEast), Glowstone{}, nil)
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		meltPos := cube.Pos{4, 10, 0}
		Icicle{}.RandomTick(meltPos, tx, r)
		if got := tx.Block(meltPos); got != (Water{Depth: 8, Still: true}) {
			t.Fatalf("lit icicle melted into %#v, want still water", got)
		}

		// Removing support beneath a standing icicle schedules its break.
		floor, stand := cube.Pos{8, 10, 0}, cube.Pos{8, 11, 0}
		tx.SetBlock(floor, Stone{}, nil)
		tx.SetBlock(stand, Icicle{Hanging: false, Thickness: SpeleothemTip, Attached: true}, nil)
		tx.SetBlock(floor, nil, nil)
		Icicle{Hanging: false, Thickness: SpeleothemTip, Attached: true}.NeighbourUpdateTick(stand, floor, tx)
		if !tx.HasScheduledBlockUpdate(stand, Icicle{Hanging: false, Thickness: SpeleothemTip, Attached: true}) {
			t.Fatal("unsupported standing icicle did not schedule break update")
		}
		Icicle{Hanging: false, Thickness: SpeleothemTip, Attached: true}.ScheduledTick(stand, tx, r)
		if got := tx.Block(stand); got != (Air{}) {
			t.Fatalf("unsupported standing icicle became %#v, want Air", got)
		}

		// Hanging icicle SurvivesFall requires sturdy support above.
		if (Icicle{Hanging: true}).SurvivesFall(cube.Pos{12, 10, 0}, tx) {
			t.Fatal("hanging icicle reported SurvivesFall without ceiling")
		}
		tx.SetBlock(cube.Pos{12, 11, 0}, PackedIce{}, nil)
		if !(Icicle{Hanging: true}).SurvivesFall(cube.Pos{12, 10, 0}, tx) {
			t.Fatal("hanging icicle failed SurvivesFall with ceiling")
		}
	})
}

func TestIceCrystalLightAndSupport(t *testing.T) {
	t.Parallel()
	if got := (IceCrystal{}).LightEmissionLevel(); got != 4 {
		t.Fatalf("IceCrystal.LightEmissionLevel() = %d, want 4", got)
	}
	for _, face := range cube.Faces() {
		c := IceCrystal{Facing: face}
		if c.Model().FaceSolid(cube.Pos{}, face, nil) {
			t.Fatalf("IceCrystal face %v should not be solid", face)
		}
		if len(c.Model().BBox(cube.Pos{}, nil)) != 1 {
			t.Fatalf("IceCrystal face %v should have 1 BBox", face)
		}
	}

	w := newMultifaceTestWorld(t)
	support, crystal := cube.Pos{0, 10, 0}, cube.Pos{1, 10, 0}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(support, Stone{}, nil)
		tx.SetBlock(crystal, IceCrystal{Facing: cube.FaceEast}, nil)
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		if got := tx.Block(crystal); got != (IceCrystal{Facing: cube.FaceEast}) {
			t.Fatalf("supported crystal became %#v", got)
		}
		tx.SetBlock(support, nil, nil)
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		if got := tx.Block(crystal); got != (Air{}) {
			t.Fatalf("unsupported crystal became %#v, want Air", got)
		}
	})
}

func TestBrittleIceChainShattersAge3Neighbour(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos, adj := cube.Pos{0, 10, 0}, cube.Pos{1, 10, 0}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, BrittleIce{Age: 3}, nil)
		tx.SetBlock(adj, BrittleIce{Age: 3}, nil)
		tx.Block(pos).(BrittleIce).shatter(pos, tx)
	})
	for range 12 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if _, air := tx.Block(adj).(Air); !air {
			t.Fatalf("adjacent age-3 brittle ice did not chain-shatter, got %#v", tx.Block(adj))
		}
	})
}
