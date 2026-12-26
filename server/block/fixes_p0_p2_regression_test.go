package block

import (
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

type testSleeper struct {
	chiseledBookshelfUser
}

func (*testSleeper) Name() string                      { return "tester" }
func (*testSleeper) UUID() uuid.UUID                   { return uuid.Nil }
func (*testSleeper) Messaget(chat.Translation, ...any) {}
func (*testSleeper) SendSleepingIndicator(int, int)    {}
func (*testSleeper) Sleep(cube.Pos)                    {}
func (*testSleeper) Sleeping() (cube.Pos, bool)        { return cube.Pos{}, false }
func (*testSleeper) Wake()                             {}

type reentrySoundViewer struct {
	world.NopViewer
	onSound func()
}

func (v *reentrySoundViewer) ViewSound(mgl64.Vec3, world.Sound) {
	if v.onSound != nil {
		v.onSound()
	}
}
func (*reentrySoundViewer) ViewSlotChange(int, item.Stack) {}

type cancelPlaceUser struct {
	pistonTestUser
	tx *world.Tx
}

func (u *cancelPlaceUser) PlaceBlock(_ cube.Pos, _ world.Block, _ *item.UseContext) {}

func TestChestAndShulkerAddRemoveViewerDoNotDeadlockOnSound(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}

	var calls atomic.Int32
	v := &reentrySoundViewer{}
	loader := world.NewLoader(2, w, v)
	t.Cleanup(func() { <-w.Exec(func(tx *world.Tx) { loader.Close(tx) }) })
	<-w.Exec(func(tx *world.Tx) {
		loader.Move(tx, pos.Vec3Centre())
		loader.Load(tx, 1)
	})

	// Chest: re-enter Opened() from ViewSound without deadlocking.
	<-w.Exec(func(tx *world.Tx) {
		c := NewChest()
		tx.SetBlock(pos, c, nil)
		v.onSound = func() {
			calls.Add(1)
			_ = c.Opened()
		}
		c.AddViewer(v, tx, pos)
		c.RemoveViewer(v, tx, pos)
	})
	if calls.Load() != 2 {
		t.Fatalf("chest sound callbacks = %d, want 2", calls.Load())
	}

	// ShulkerBox: re-acquire viewerMu from ViewSound without deadlocking.
	calls.Store(0)
	<-w.Exec(func(tx *world.Tx) {
		s := NewShulkerBox()
		tx.SetBlock(pos, s, nil)
		v.onSound = func() {
			calls.Add(1)
			s.viewerMu.RLock()
			s.viewerMu.RUnlock()
		}
		s.AddViewer(v, tx, pos)
		s.RemoveViewer(v, tx, pos)
	})
	if calls.Load() != 1 {
		t.Fatalf("shulker sound callbacks = %d, want 1", calls.Load())
	}
}

func TestChestCancelledPlacementDoesNotPairNeighbour(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	existingPos := cube.Pos{0, 65, 0}
	placedPos := cube.Pos{0, 65, 1}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 64, 0}, Stone{}, nil)
		tx.SetBlock(cube.Pos{0, 64, 1}, Stone{}, nil)
		c := NewChest()
		c.Facing = cube.East
		tx.SetBlock(existingPos, c, nil)

		u := &cancelPlaceUser{pistonTestUser: pistonTestUser{rot: cube.Rotation{90, 0}}, tx: tx}
		if (Chest{}).UseOnBlock(cube.Pos{0, 64, 1}, cube.FaceUp, mgl64.Vec3{}, tx, u, &item.UseContext{}) {
			t.Fatal("cancelled chest placement returned true")
		}
		if got := tx.Block(existingPos).(Chest); got.Paired() {
			t.Fatal("neighbour chest was paired even though placement was cancelled")
		}
		if _, air := tx.Block(placedPos).(Air); !air {
			t.Fatalf("cancelled placement left %T at %v", tx.Block(placedPos), placedPos)
		}
	})
}

func TestChestPairAndUnpairClearOldInventories(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	posA, posB := cube.Pos{0, 64, 0}, cube.Pos{0, 64, 1}
	<-w.Exec(func(tx *world.Tx) {
		a := NewChest()
		a.Facing = cube.East
		b := NewChest()
		b.Facing = cube.East
		oldAInv, oldBInv := a.inventory, b.inventory
		_ = oldAInv.SetItem(0, item.NewStack(item.Diamond{}, 4))
		_ = oldBInv.SetItem(0, item.NewStack(item.GoldIngot{}, 2))
		tx.SetBlock(posA, a, nil)
		tx.SetBlock(posB, b, nil)

		pa, pb, ok := a.pair(tx, posA, posB, a)
		if !ok {
			t.Fatal("pair failed")
		}
		if !oldAInv.Empty() || !oldBInv.Empty() {
			t.Fatal("old single chest inventories were not cleared on pair")
		}
		pairedA, pairedB := pa.(Chest), pb.(Chest)
		oldPairInv := pairedA.pairInv
		oldPairedAInv, oldPairedBInv := pairedA.inventory, pairedB.inventory
		tx.SetBlock(posA, pairedA, nil)
		tx.SetBlock(posB, pairedB, nil)

		ua, ub, ok := pairedA.unpair(tx, posA, pairedA)
		if !ok {
			t.Fatal("unpair failed")
		}
		if !oldPairInv.Empty() || !oldPairedAInv.Empty() || !oldPairedBInv.Empty() {
			t.Fatal("old double chest inventories were not cleared on unpair")
		}
		if st, _ := ua.(Chest).inventory.Item(0); st.Count() != 4 {
			t.Fatalf("unpaired half A lost items: %v", st)
		}
		if st, _ := ub.(Chest).inventory.Item(0); st.Count() != 2 {
			t.Fatalf("unpaired half B lost items: %v", st)
		}
	})
}

func TestShulkerBoxBreakClearsOldInventoryAndKeepsDrop(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	reg := world.EntityRegistryConfig{
		Item: func(opts world.EntitySpawnOpts, st any) *world.EntityHandle {
			if s, ok := st.(item.Stack); ok {
				dropped = append(dropped, s)
			}
			return opts.New(dispenserTestEntityType{}, dispenserTestEntityConfig{})
		},
	}.New([]world.EntityType{dispenserTestEntityType{}})
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: reg}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		s := NewShulkerBox()
		oldInv := s.inventory
		_ = oldInv.SetItem(0, item.NewStack(item.Diamond{}, 64))
		tx.SetBlock(pos, s, nil)
		breakBlock(s, pos, tx)
		if !oldInv.Empty() {
			t.Fatal("old shulker box inventory was not cleared on break")
		}
		if len(dropped) != 1 {
			t.Fatalf("dropped %d stacks, want 1", len(dropped))
		}
		dropBox := dropped[0].Item().(ShulkerBox)
		if st, _ := dropBox.inventory.Item(0); st.Count() != 64 {
			t.Fatalf("dropped shulker lost items: %v", st)
		}
	})
}

func TestPistonMoveBarrelResetsOpenAndClearsOldInventory(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pistonPos, from, to := cube.Pos{0, 64, 0}, cube.Pos{1, 64, 0}, cube.Pos{2, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		b := NewBarrel()
		b.Open = true
		oldInv := b.inventory
		_ = oldInv.SetItem(0, item.NewStack(item.IronIngot{}, 9))
		tx.SetBlock(pistonPos, Piston{Facing: cube.FaceEast}, nil)
		tx.SetBlock(from, b, nil)
		p := tx.Block(pistonPos).(Piston)
		if !p.spawnMovingBlocks(pistonPos, []cube.Pos{from}, cube.FaceEast, true, tx) {
			t.Fatal("spawnMovingBlocks failed")
		}
		if !oldInv.Empty() {
			t.Fatal("old barrel inventory was not cleared when moved by piston")
		}
		mb := tx.Block(to).(MovingBlock)
		if mb.Moving.(Barrel).Open {
			t.Fatal("moved barrel retained Open=true")
		}
		mb.restore(to, tx)
		moved := tx.Block(to).(Barrel)
		if moved.Open {
			t.Fatal("restored barrel is Open=true")
		}
		if st, _ := moved.inventory.Item(0); st.Count() != 9 {
			t.Fatalf("restored barrel lost items: %v", st)
		}
	})
}

func TestChiseledBookshelfRetrieveSetsHeldItemSetAndBreakDropsBooks(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	reg := world.EntityRegistryConfig{
		Item: func(opts world.EntitySpawnOpts, st any) *world.EntityHandle {
			if s, ok := st.(item.Stack); ok {
				dropped = append(dropped, s)
			}
			return opts.New(dispenserTestEntityType{}, dispenserTestEntityConfig{})
		},
	}.New([]world.EntityType{dispenserTestEntityType{}})
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: reg}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}
	user := &chiseledBookshelfUser{held: item.NewStack(item.Book{}, 1), inv: inventory.New(36, nil)}
	<-w.Exec(func(tx *world.Tx) {
		b := NewChiseledBookshelf()
		b.Facing = cube.North
		tx.SetBlock(pos, b, nil)
		b.ActivateAt(pos, cube.FaceNorth, mgl64.Vec3{0.1, 0.8, 0.5}, tx, user, &item.UseContext{})
		user.held = item.Stack{}
		ctx := &item.UseContext{}
		tx.Block(pos).(ChiseledBookshelf).ActivateAt(pos, cube.FaceNorth, mgl64.Vec3{0.1, 0.8, 0.5}, tx, user, ctx)
		if !ctx.HeldItemSet {
			t.Fatal("empty-hand retrieve did not set ctx.HeldItemSet")
		}
		full := NewChiseledBookshelf()
		full.Items[0] = item.NewStack(item.Book{}, 1)
		full.Items[3] = item.NewStack(item.EnchantedBook{}, 1)
		tx.SetBlock(pos, full, nil)
		breakBlock(full, pos, tx)
		if len(dropped) != 2 {
			t.Fatalf("breaking chiseled bookshelf dropped %d books, want 2", len(dropped))
		}
	})
}

func TestCrafterUserDataShapelessPreservesShulkerContents(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	src := NewShulkerBox()
	src.Type = RedShulkerBox()
	_ = src.inventory.SetItem(0, item.NewStack(item.Diamond{}, 7))
	dst := ShulkerBox{Type: BlueShulkerBox()}
	r := recipe.NewUserDataShapeless(
		[]recipe.Item{item.NewStack(src, 1), item.NewStack(item.Dye{Colour: item.ColourBlue()}, 1)},
		item.NewStack(dst, 1),
		"crafting_table",
	)
	input := make([]item.Stack, 9)
	input[0] = item.NewStack(src, 1)
	input[1] = item.NewStack(item.Dye{Colour: item.ColourBlue()}, 1)
	out, ok := matchCrafterUserDataShapeless(r, input, w.BlockRegistry())
	if !ok {
		t.Fatal("matchCrafterUserDataShapeless failed")
	}
	gotBox, ok := out.Item().(ShulkerBox)
	if !ok {
		t.Fatalf("output item = %T, want ShulkerBox", out.Item())
	}
	if st, _ := gotBox.inventory.Item(0); st.Count() != 7 {
		t.Fatalf("crafted shulker lost contents: %v", st)
	}
}

func TestExplosionExemptsShulkerBoxAndLecternBookFromDecay(t *testing.T) {
	t.Parallel()
	var dropped []item.Stack
	reg := world.EntityRegistryConfig{
		Item: func(opts world.EntitySpawnOpts, st any) *world.EntityHandle {
			if s, ok := st.(item.Stack); ok {
				dropped = append(dropped, s)
			}
			return opts.New(dispenserTestEntityType{}, dispenserTestEntityConfig{})
		},
	}.New([]world.EntityType{dispenserTestEntityType{}})
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: reg}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		sPos, lPos := cube.Pos{0, 64, 1}, cube.Pos{0, 64, -1}
		s := NewShulkerBox()
		_ = s.inventory.SetItem(0, item.NewStack(item.Diamond{}, 3))
		tx.SetBlock(sPos, s, nil)
		tx.SetBlock(lPos, Lectern{Book: item.NewStack(item.WrittenBook{Title: "Keep"}, 1)}, nil)
		ExplosionConfig{
			ItemDropChance: 0.0001,
			RandSource:     rand.NewPCG(1, 2),
		}.Explode(tx, world.BlockExplosionSource{Pos: cube.Pos{0, 64, 0}, ExplosionSize: 4})
	})
	var gotShulker, gotBook bool
	for _, st := range dropped {
		if sb, ok := st.Item().(ShulkerBox); ok {
			if inside, _ := sb.inventory.Item(0); inside.Count() == 3 {
				gotShulker = true
			}
		}
		if wb, ok := st.Item().(item.WrittenBook); ok && wb.Title == "Keep" {
			gotBook = true
		}
	}
	if !gotShulker || !gotBook {
		t.Fatalf("explosion drops missing exempt items: shulker=%v book=%v", gotShulker, gotBook)
	}
}

func TestSpeleothemMergeDoesNotOverwriteFloorOrCeilingAndIcicleAttached(t *testing.T) {
	t.Parallel()
	w := newMultifaceTestWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(cube.Pos{0, 12, 0}, Bedrock{}, nil)
		tx.SetBlock(cube.Pos{0, 11, 0}, PointedDripstone{Hanging: true, Thickness: SpeleothemTip}, nil)
		tx.SetBlock(cube.Pos{0, 10, 0}, PointedDripstone{Hanging: false, Thickness: SpeleothemTip}, nil)
		tx.SetBlock(cube.Pos{0, 9, 0}, Bedrock{}, nil)

		speleothemGrow(PointedDripstone{Hanging: true}, tx, cube.Pos{0, 11, 0}, true)
		if _, ok := tx.Block(cube.Pos{0, 9, 0}).(Bedrock); !ok {
			t.Fatal("downward tip merge destroyed floor bedrock")
		}
		if got := tx.Block(cube.Pos{0, 11, 0}); got != (PointedDripstone{Hanging: true, Thickness: SpeleothemTipMerge}) {
			t.Fatalf("top segment = %#v", got)
		}
		if got := tx.Block(cube.Pos{0, 10, 0}); got != (PointedDripstone{Hanging: false, Thickness: SpeleothemTipMerge}) {
			t.Fatalf("bottom segment = %#v", got)
		}

		// Icicle grown downward from an attached ceiling icicle must not propagate Attached: true mid-air.
		tx.SetBlock(cube.Pos{2, 12, 0}, PackedIce{}, nil)
		root := Icicle{Hanging: true, Thickness: SpeleothemTip, Attached: true}
		tx.SetBlock(cube.Pos{2, 11, 0}, root, nil)
		speleothemGrow(root, tx, cube.Pos{2, 11, 0}, true)
		if grown := tx.Block(cube.Pos{2, 10, 0}).(Icicle); grown.Attached {
			t.Fatal("mid-air grown icicle inherited Attached=true")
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

func TestJukeboxAdvancePlaylistDoesNotDuplicateOverstackedDiscs(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	jPos, cPos := cube.Pos{0, 64, 0}, cube.Pos{0, 65, 0}
	<-w.Exec(func(tx *world.Tx) {
		chest := NewChest()
		_ = chest.inventory.SetItem(0, item.NewStack(item.MusicDisc{}, 5))
		stored, _ := chest.inventory.Item(0)
		tx.SetBlock(cPos, chest, nil)
		tx.SetBlock(jPos, Jukebox{}, nil)
		tx.Block(jPos).(Jukebox).advancePlaylist(jPos, tx, chest.inventory, 0)
		total := tx.Block(jPos).(Jukebox).Item.Count()
		for _, st := range chest.inventory.Slots() {
			total += st.Count()
		}
		if total != stored.Count() {
			t.Fatalf("total disc count after advancePlaylist = %d, want %d", total, stored.Count())
		}
	})
}

func TestBedSafeSpawnAndRespawnAnchorReturn(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.Overworld}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		footPos, headPos := cube.Pos{0, 64, 0}, cube.Pos{0, 64, 1}
		foot := Bed{Facing: cube.South}
		head := Bed{Facing: cube.South, Head: true}
		tx.SetBlock(footPos, foot, nil)
		tx.SetBlock(headPos, head, nil)
		// Solid floor under all candidate offsets, solid glass/ceiling blocking offsets.
		for x := -2; x <= 2; x++ {
			for z := -2; z <= 3; z++ {
				tx.SetBlock(cube.Pos{x, 63, z}, Stone{}, nil)
				tx.SetBlock(cube.Pos{x, 65, z}, Stone{}, nil)
			}
		}
		if pos, ok := foot.SafeSpawn(footPos, tx); ok {
			t.Fatalf("SafeSpawn accepted blocked y+1 position %v", pos)
		}
		// Glass at y with open y+1 must be rejected.
		tx.SetBlock(cube.Pos{1, 64, 0}, Glass{}, nil)
		tx.SetBlock(cube.Pos{1, 65, 0}, Air{}, nil)
		if pos, ok := foot.SafeSpawn(footPos, tx); ok {
			t.Fatalf("SafeSpawn accepted solid Glass at %v", pos)
		}
		// Clear candidate spot -> accepted.
		tx.SetBlock(cube.Pos{1, 64, 0}, Air{}, nil)
		if pos, ok := foot.SafeSpawn(footPos, tx); !ok || pos != (cube.Pos{1, 64, 0}) {
			t.Fatalf("SafeSpawn = (%v, %v), want ({1 64 0}, true)", pos, ok)
		}

		// RespawnAnchor explosion in Overworld returns true.
		anchorPos := cube.Pos{10, 64, 0}
		tx.SetBlock(anchorPos, RespawnAnchor{Charge: 1}, nil)
		u := &testSleeper{}
		if !tx.Block(anchorPos).(RespawnAnchor).Activate(anchorPos, cube.FaceUp, tx, u, &item.UseContext{}) {
			t.Fatal("RespawnAnchor explosion in Overworld returned false")
		}
	})
}

func TestEndPortalFrameHasNoBlockEntityAndStructureBlockLimitsAndBannerCap(t *testing.T) {
	t.Parallel()
	if _, ok := any(EndPortalFrame{}).(world.NBTer); ok {
		t.Fatal("EndPortalFrame must not implement world.NBTer")
	}

	// StructureBlock: Y limit 384, X/Z limit 64, Offset clamped, UTF-8 safe truncation.
	sb := StructureBlock{}.DecodeNBT(map[string]any{
		"xStructureSize":   int32(100),
		"yStructureSize":   int32(500),
		"zStructureSize":   int32(-5),
		"xStructureOffset": int32(-100),
		"yStructureOffset": int32(400),
		"zStructureOffset": int32(100),
		"structureName":    strings.Repeat("é", 200), // 400 bytes, 2-byte UTF-8 runes
	}).(StructureBlock)
	if sb.Size != [3]int{64, 384, 0} {
		t.Fatalf("StructureBlock.Size = %v, want [64 384 0]", sb.Size)
	}
	if sb.Offset != (cube.Pos{-64, 384, 64}) {
		t.Fatalf("StructureBlock.Offset = %v, want {-64 384 64}", sb.Offset)
	}
	if len(sb.Name) > maxStructureNameLen || !utf8.ValidString(sb.Name) {
		t.Fatalf("StructureBlock.Name len=%d validUTF8=%v", len(sb.Name), utf8.ValidString(sb.Name))
	}

	// Banner: DecodeNBT preserves up to 16 patterns.
	rawPatterns := make([]any, 20)
	for i := range rawPatterns {
		rawPatterns[i] = map[string]any{"Pattern": "flo", "Color": int32(1)}
	}
	b := Banner{}.DecodeNBT(map[string]any{"Patterns": rawPatterns}).(Banner)
	if len(b.Patterns) != 16 {
		t.Fatalf("Banner decoded %d patterns, want 16", len(b.Patterns))
	}
}

func TestSmelterWetSpongePreservesStackedBuckets(t *testing.T) {
	t.Parallel()
	s := newSmelter()
	_ = s.inventory.SetItem(0, item.NewStack(Sponge{Wet: true}, 1))
	_ = s.inventory.SetItem(1, item.NewStack(item.Coal{}, 1))
	s.tickSmelting(item.Smelting, false)
	_ = s.inventory.SetItem(1, item.NewStack(item.Bucket{}, 16))
	for range 199 {
		s.tickSmelting(item.Smelting, false)
	}
	fuel, _ := s.inventory.Item(1)
	if fuel.Count() != 16 {
		t.Fatalf("stacked empty buckets overwritten: count = %d, want 16", fuel.Count())
	}
}

type hardenCaptureHandler struct {
	world.NopHandler
	positions []cube.Pos
}

func (h *hardenCaptureHandler) HandleLiquidHarden(_ *world.Context, pos cube.Pos, _, _, _ world.Block) {
	h.positions = append(h.positions, pos)
}

func TestWaterHardenChecksFlownIntoByAndReportsHardenedPos(t *testing.T) {
	t.Parallel()
	h := &hardenCaptureHandler{}
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	w.Handle(h)
	t.Cleanup(func() { _ = w.Close() })
	waterPos := cube.Pos{0, 64, 0}
	sideLavaPos := waterPos.Side(cube.FaceEast)
	topLavaPos := waterPos.Side(cube.FaceUp)
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(waterPos, Water{Depth: 8, Still: true}, nil)
		tx.SetBlock(topLavaPos, Lava{Depth: 8, Still: true}, nil)
		tx.SetBlock(sideLavaPos, Lava{Depth: 8, Still: true}, nil)
		if !(Water{Depth: 8, Still: true}).Harden(waterPos, tx, &sideLavaPos) {
			t.Fatal("sideways lava harden returned false")
		}
		// Water must NOT have turned into stone just because lava sits above it.
		if _, isWater := tx.Block(waterPos).(Water); !isWater {
			t.Fatalf("waterPos became %T instead of staying Water", tx.Block(waterPos))
		}
		// Side lava must have hardened into Obsidian and event pos must be sideLavaPos.
		if _, isObs := tx.Block(sideLavaPos).(Obsidian); !isObs {
			t.Fatalf("sideLavaPos became %T, want Obsidian", tx.Block(sideLavaPos))
		}
	})
	if len(h.positions) != 1 || h.positions[0] != sideLavaPos {
		t.Fatalf("HandleLiquidHarden positions = %v, want [%v]", h.positions, sideLavaPos)
	}
}

func TestWaterConversionGameruleAndFenceAndLavaAndHardenEventPos(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}
	r := rand.New(rand.NewPCG(1, 2))
	<-w.Exec(func(tx *world.Tx) {
		// Over stone with rule=false: must NOT convert.
		_ = tx.World().SetGameRule("water_source_conversion", false)
		tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
		tx.SetLiquid(pos.Side(cube.FaceNorth), Water{Depth: 8, Still: true})
		tx.SetLiquid(pos.Side(cube.FaceSouth), Water{Depth: 8, Still: true})
		tx.SetLiquid(pos, Water{Depth: 7, Still: true})
		Water{Depth: 7, Still: true}.ScheduledTick(pos, tx, r)
		if l, _ := tx.Liquid(pos); l.LiquidDepth() == 8 && !l.LiquidFalling() {
			t.Fatal("water converted to source with water_source_conversion=false")
		}
		// Over fence with rule=true: must NOT convert.
		_ = tx.World().SetGameRule("water_source_conversion", true)
		tx.SetBlock(pos.Side(cube.FaceDown), WoodFence{Wood: OakWood()}, nil)
		tx.SetLiquid(pos, Water{Depth: 7, Still: true})
		Water{Depth: 7, Still: true}.ScheduledTick(pos, tx, r)
		if l, _ := tx.Liquid(pos); l.LiquidDepth() == 8 && !l.LiquidFalling() {
			t.Fatal("infinite water formed over fence")
		}
		// Over lava with rule=true: must NOT convert.
		tx.SetBlock(pos.Side(cube.FaceDown), Lava{Depth: 8, Still: true}, nil)
		tx.SetLiquid(pos, Water{Depth: 7, Still: true})
		Water{Depth: 7, Still: true}.ScheduledTick(pos, tx, r)
		if l, _ := tx.Liquid(pos); l.LiquidDepth() == 8 && !l.LiquidFalling() {
			t.Fatal("infinite water formed over lava")
		}
		// Over stone with rule=true: MUST convert.
		tx.SetBlock(pos.Side(cube.FaceDown), Stone{}, nil)
		tx.SetLiquid(pos, Water{Depth: 7, Still: true})
		Water{Depth: 7, Still: true}.ScheduledTick(pos, tx, r)
		if l, _ := tx.Liquid(pos); l.LiquidDepth() != 8 || l.LiquidFalling() {
			t.Fatalf("water did not convert over stone: %#v", l)
		}
	})
}

func TestCreakingHeartTickMutatesInPlaceWithoutResettingBlockEntity(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	t.Cleanup(func() { _ = w.Close() })
	pos := cube.Pos{0, 64, 0}
	<-w.Exec(func(tx *world.Tx) {
		h := NewCreakingHeart()
		h.State = CreakingHeartDormant
		h.data.ticker = 5
		tx.SetBlock(pos, h, nil)
		h.Tick(1, pos, tx)
		if h.data.ticker != 4 {
			t.Fatalf("ticker = %d, want 4", h.data.ticker)
		}
	})
}
