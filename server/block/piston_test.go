package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type pistonTestUser struct {
	pos mgl64.Vec3
	rot cube.Rotation
}

func (*pistonTestUser) Close() error                        { return nil }
func (*pistonTestUser) H() *world.EntityHandle              { return nil }
func (u *pistonTestUser) Position() mgl64.Vec3              { return u.pos }
func (u *pistonTestUser) Rotation() cube.Rotation           { return u.rot }
func (*pistonTestUser) HeldItems() (item.Stack, item.Stack) { return item.Stack{}, item.Stack{} }
func (*pistonTestUser) SetHeldItems(item.Stack, item.Stack) {}
func (*pistonTestUser) UsingItem() bool                     { return false }
func (*pistonTestUser) ReleaseItem()                        {}
func (*pistonTestUser) UseItem()                            {}

// TestPistonFacing checks pistons face the way BDS places and encodes them:
// the head points up or down at a user standing in a neighbouring block
// column, and back at the user otherwise. BDS numbers horizontal piston
// directions opposite to other blocks: facing_direction 4 pushes east.
func TestPistonFacing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		face cube.Face
		pos  mgl64.Vec3
		rot  cube.Rotation
		want uint8
	}{
		{"down", cube.FaceDown, mgl64.Vec3{0.5, -1, 0.5}, cube.Rotation{}, 0},
		{"up", cube.FaceUp, mgl64.Vec3{0.5, 3, 0.5}, cube.Rotation{}, 1},
		{"north", cube.FaceNorth, mgl64.Vec3{0.5, 1, -3}, cube.Rotation{0, 0}, 3},
		{"south", cube.FaceSouth, mgl64.Vec3{0.5, 1, 3}, cube.Rotation{180, 0}, 2},
		{"west", cube.FaceWest, mgl64.Vec3{-3, 1, 0.5}, cube.Rotation{-90, 0}, 5},
		{"east", cube.FaceEast, mgl64.Vec3{3, 1, 0.5}, cube.Rotation{90, 0}, 4},
		{"above two columns away", cube.FaceEast, mgl64.Vec3{2.3, 3, 0.5}, cube.Rotation{90, 0}, 4},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			w := world.Config{Synchronous: true}.New()
			defer w.Close()
			pos := cube.Pos{0, 0, 0}
			ctx := &item.UseContext{}
			w.Exec(func(tx *world.Tx) {
				Piston{}.UseOnBlock(pos, cube.FaceUp, mgl64.Vec3{}, tx, &pistonTestUser{pos: test.pos, rot: test.rot}, ctx)
				placed := tx.Block(pos).(Piston)
				if placed.Facing != test.face {
					t.Fatalf("placed facing = %v, want %v", placed.Facing, test.face)
				}
			})

			piston := Piston{Facing: test.face}
			_, properties := piston.EncodeBlock()
			if got := properties["facing_direction"]; got != int32(test.want) {
				t.Fatalf("facing_direction = %v (%T), want %d (int32)", got, got, test.want)
			}
			decoded := piston.DecodeNBT(piston.EncodeNBT()).(Piston)
			if decoded.Facing != test.face {
				t.Fatalf("decoded facing = %v, want runtime state %v", decoded.Facing, test.face)
			}
		})
	}
}

// This test isolates moving-block restoration. Native input and actor timing
// are checked separately against the complete per-tick BDS fixtures.
func TestPistonMovingBlockRestoration(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	pos := cube.Pos{0, 0, 0}
	piston := Piston{Facing: cube.FaceEast, Sticky: true}
	blockPos := pos.Side(cube.FaceEast)
	sourcePos := pos.Side(cube.FaceWest)
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, piston, nil)
		tx.SetBlock(blockPos, Stone{}, nil)
		tx.SetBlock(sourcePos, RedstoneBlock{}, nil)
		piston.Powered = true
		if !piston.doMove(pos, tx, true) {
			t.Fatal("could not start push")
		}
		got, ok := tx.Block(pos).(Piston)
		if !ok || !got.Moving || !got.Extending || !got.Powered {
			t.Fatalf("powered piston = %#v, want extending and powered", tx.Block(pos))
		}
		if head, ok := tx.Block(blockPos).(PistonHead); !ok || head.Facing != cube.FaceEast || !head.Sticky {
			t.Fatalf("piston head = %#v, want east sticky head", tx.Block(blockPos))
		}
		if moving, ok := tx.Block(blockPos.Side(cube.FaceEast)).(MovingBlock); !ok || moving.PistonPos != pos {
			t.Fatalf("moving block = %#v, want block moved east", tx.Block(blockPos.Side(cube.FaceEast)))
		}
	})
	w.AdvanceTick()
	w.AdvanceTick()
	w.AdvanceTick()

	<-w.Exec(func(tx *world.Tx) {
		if _, ok := tx.Block(blockPos).(PistonHead); !ok {
			t.Fatalf("extended piston head missing: %#v", tx.Block(blockPos))
		}
		tx.SetBlock(sourcePos, Air{}, nil)
		piston, ok := tx.Block(pos).(Piston)
		if !ok {
			t.Fatalf("piston = %#v", tx.Block(pos))
		}
		piston.Powered = false
		if !piston.doMove(pos, tx, false) {
			t.Fatal("could not start pull")
		}
		piston = tx.Block(pos).(Piston)
		if !piston.Moving || piston.Extending || piston.Powered {
			t.Fatalf("retracting piston = %#v", piston)
		}
	})
	w.AdvanceTick()
	w.AdvanceTick()
	w.AdvanceTick()

	<-w.Exec(func(tx *world.Tx) {
		if _, ok := tx.Block(blockPos).(Stone); !ok {
			t.Fatalf("sticky piston did not retract block: %#v", tx.Block(blockPos))
		}
		if _, ok := tx.Block(blockPos.Side(cube.FaceEast)).(Air); !ok {
			t.Fatalf("moving block remained after retraction: %#v", tx.Block(blockPos.Side(cube.FaceEast)))
		}
	})
}

func TestPistonRedstoneDirections(t *testing.T) {
	t.Parallel()
	for _, facing := range cube.Faces() {
		t.Run(facing.String(), func(t *testing.T) {
			w := world.Config{Synchronous: true}.New()
			defer w.Close()

			pos := cube.Pos{0, 0, 0}
			piston := Piston{Facing: facing}
			<-w.Exec(func(tx *world.Tx) {
				tx.SetBlock(pos.Side(facing.Opposite()), RedstoneBlock{}, nil)
				if !piston.shouldExtend(pos, tx) {
					t.Fatal("piston did not accept power from behind")
				}
				tx.SetBlock(pos.Side(facing.Opposite()), Air{}, nil)
				tx.SetBlock(pos.Side(facing), RedstoneBlock{}, nil)
				if piston.shouldExtend(pos, tx) {
					t.Fatal("piston accepted power from its facing side")
				}
			})
		})
	}
}

func TestPistonNBT(t *testing.T) {
	t.Parallel()
	piston := Piston{
		Facing: cube.FaceNorth, Sticky: true, Moving: true, Powered: true,
		Extending: true, Progress: 0.5, LastProgress: 0,
		State: pistonStateExtending, NewState: pistonStateExtending,
		Attached: []cube.Pos{{1, 2, 3}},
	}
	decoded := piston.DecodeNBT(piston.EncodeNBT()).(Piston)
	if decoded.Facing != piston.Facing || decoded.Sticky != piston.Sticky || decoded.Powered != piston.Powered ||
		decoded.Extending != piston.Extending || decoded.State != piston.State || len(decoded.Attached) != 1 || decoded.Attached[0] != (cube.Pos{1, 2, 3}) {
		t.Fatalf("decoded piston = %#v, want %#v", decoded, piston)
	}
	legacy := (Piston{Facing: cube.FaceWest, Sticky: true}).DecodeNBT(map[string]any{}).(Piston)
	if legacy.Facing != cube.FaceWest || !legacy.Sticky {
		t.Fatalf("NBT without facing state changed runtime properties: %#v", legacy)
	}

	moving := MovingBlock{Moving: Chest{}, PistonPos: cube.Pos{4, 5, 6}, MovingEntity: map[string]any{"id": "Chest"}}
	decodedMoving := moving.DecodeNBT(moving.EncodeNBT()).(MovingBlock)
	if _, ok := decodedMoving.Moving.(Chest); !ok || decodedMoving.PistonPos != moving.PistonPos || decodedMoving.MovingEntity["id"] != "Chest" {
		t.Fatalf("decoded moving block = %#v, want %#v", decodedMoving, moving)
	}
}

func TestPistonRestoresMovingBlockWithRegistry(t *testing.T) {
	t.Parallel()
	registry, custom := containerTestBlockRegistry()
	w := world.Config{Synchronous: true, Blocks: registry}.New()
	defer w.Close()

	chest := NewChest()
	if err := chest.inventory.SetItem(0, item.NewStack(custom, 2)); err != nil {
		t.Fatal(err)
	}
	movingNBT := world.DecodeNBT(MovingBlock{}, MovingBlock{
		Moving:       custom,
		MovingEntity: chest.EncodeNBT(),
		PistonPos:    cube.Pos{},
	}.EncodeNBT(), registry).(MovingBlock)
	if movingNBT.Moving != custom {
		t.Fatalf("moving block = %#v, want %#v", movingNBT.Moving, custom)
	}

	<-w.Exec(func(tx *world.Tx) {
		movingPos := cube.Pos{2, 0, 0}
		tx.SetBlock(movingPos, MovingBlock{Moving: Chest{}, MovingEntity: movingNBT.MovingEntity}, nil)
		piston := Piston{Facing: cube.FaceEast, Extending: true, Attached: []cube.Pos{{1, 0, 0}}}
		piston.finishMove(cube.Pos{}, tx)
		decoded := tx.Block(movingPos).(Chest)
		got, err := decoded.inventory.Item(0)
		if err != nil {
			t.Fatal(err)
		}
		if got.Count() != 2 || got.Item() != custom {
			t.Fatalf("moved chest item = %#v x%d, want %#v x2", got.Item(), got.Count(), custom)
		}
	})
}

// TestLegacyExtendedPistonHeadIsTurnedBack loads an extended piston as
// earlier versions saved it: horizontal facings encoded the other way
// round, the piston's own facing kept in its NBT. Its first tick turns the
// head, which loaded backwards, to face the way the piston pushes.
func TestLegacyExtendedPistonHeadIsTurnedBack(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos := cube.Pos{0, 64, 0}
		// The old state facing_direction 5 now decodes as a piston pushing
		// west; its NBT still says east.
		loaded := Piston{Facing: cube.FaceWest}.DecodeNBT(map[string]any{
			"id": "PistonArm", "facing": uint8(cube.FaceEast), "State": uint8(pistonStateExtended), "NewState": uint8(pistonStateExtended),
			"Progress": float32(1), "LastProgress": float32(1),
		}).(Piston)
		if loaded.Facing != cube.FaceEast {
			t.Fatalf("loaded piston faces %v, want east", loaded.Facing)
		}
		tx.SetBlock(pos, loaded, nil)
		tx.SetBlock(pos.Side(cube.FaceEast), PistonHead{Facing: cube.FaceWest}, nil)
		tx.Block(pos).(Piston).Tick(0, pos, tx)
		if head := tx.Block(pos.Side(cube.FaceEast)).(PistonHead); head.Facing != cube.FaceEast {
			t.Fatalf("head faces %v after the first tick, want east", head.Facing)
		}
		if !tx.Block(pos).(Piston).extended(pos, tx) {
			t.Fatal("repaired piston is not extended")
		}
	})
}

// TestBlockedPistonWantsToExtend checks a powered piston that cannot push
// stays retracted with NewState extending in its actor, as BDS sends it, and
// goes back to NewState retracted once unpowered.
func TestBlockedPistonWantsToExtend(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	pos, source := cube.Pos{0, 0, 0}, cube.Pos{-1, 0, 0}
	<-w.Exec(func(tx *world.Tx) {
		tx.SetBlock(pos, Piston{Facing: cube.FaceEast}, nil)
		tx.SetBlock(pos.Side(cube.FaceEast), Obsidian{}, nil)
		tx.SetBlock(source, RedstoneBlock{}, nil)
	})
	for range 4 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		got := tx.Block(pos).(Piston)
		if got.Moving || got.State != pistonStateRetracted || got.NewState != pistonStateExtending {
			t.Fatalf("blocked piston State/NewState = %d/%d moving %v, want 0/1 still", got.State, got.NewState, got.Moving)
		}
		tx.SetBlock(source, Air{}, nil)
	})
	for range 4 {
		w.AdvanceTick()
	}
	<-w.Exec(func(tx *world.Tx) {
		if got := tx.Block(pos).(Piston); got.NewState != pistonStateRetracted {
			t.Fatalf("unpowered blocked piston NewState = %d, want 0", got.NewState)
		}
	})
}

type containerCloseViewer struct {
	ContainerViewer
	closed int
}

func (v *containerCloseViewer) ViewSlotChange(int, item.Stack) {}
func (v *containerCloseViewer) CloseMenu(bool)                 { v.closed++ }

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

func TestPistonDetachesFurnacesAndBrewingStand(t *testing.T) {
	pos := cube.Pos{0, 64, 0}

	checkSmelter := func(name string, b world.Block, s *smelter) {
		t.Run(name, func(t *testing.T) {
			_ = s.inventory.SetItem(0, item.NewStack(item.IronIngot{}, 4))
			s.storedXP = 12
			v := &containerCloseViewer{}
			s.AddViewer(v, nil, pos)
			detachAndClearMovedContainer(pos, b, nil, nil)
			if !s.inventory.Empty() {
				t.Fatalf("%s inventory not cleared", name)
			}
			if got := s.Experience(); got != 0 {
				t.Fatalf("%s stored XP = %d, want 0", name, got)
			}
			if len(s.viewers) != 0 || v.closed != 1 {
				t.Fatalf("%s viewers=%d closed=%d, want 0 and 1", name, len(s.viewers), v.closed)
			}
		})
	}

	f := NewFurnace(cube.North)
	checkSmelter("furnace", f, f.smelter)

	bf := NewBlastFurnace(cube.North)
	checkSmelter("blast_furnace", bf, bf.smelter)

	sm := NewSmoker(cube.North)
	checkSmelter("smoker", sm, sm.smelter)

	t.Run("brewing_stand", func(t *testing.T) {
		bs := NewBrewingStand()
		_ = bs.inventory.SetItem(0, item.NewStack(item.BlazePowder{}, 3))
		v := &containerCloseViewer{}
		bs.AddViewer(v, nil, pos)
		detachAndClearMovedContainer(pos, bs, nil, nil)
		if !bs.inventory.Empty() {
			t.Fatal("brewing stand inventory not cleared")
		}
		if len(bs.viewers) != 0 || v.closed != 1 {
			t.Fatalf("brewing stand viewers=%d closed=%d, want 0 and 1", len(bs.viewers), v.closed)
		}
	})
}

func TestPistonBreaksDoubleFlowerOnce(t *testing.T) {
	var dropped []item.Stack
	w := newDropRecordingWorld(t, &dropped)

	<-w.Exec(func(tx *world.Tx) {
		pistonPos := cube.Pos{0, 64, 0}
		p := Piston{Facing: cube.FaceEast, Sticky: true}
		tx.SetBlock(pistonPos, p, nil)
		tx.SetBlock(cube.Pos{1, 64, 0}, Slime{}, nil)
		tx.SetBlock(cube.Pos{1, 65, 0}, Slime{}, nil)
		tx.SetBlock(cube.Pos{2, 64, 0}, DoubleFlower{Type: RoseBush(), UpperPart: false}, nil)
		tx.SetBlock(cube.Pos{2, 65, 0}, DoubleFlower{Type: RoseBush(), UpperPart: true}, nil)

		if !p.doMove(pistonPos, tx, true) {
			t.Fatal("expected piston push to succeed")
		}
		if len(dropped) != 1 {
			t.Fatalf("piston pushed 2-block flower dropped %d items (%v), want 1", len(dropped), dropped)
		}
		df, ok := dropped[0].Item().(DoubleFlower)
		if !ok || df != (DoubleFlower{Type: RoseBush()}) {
			t.Fatalf("dropped item = %#v, want clean RoseBush", dropped[0].Item())
		}
	})
}
