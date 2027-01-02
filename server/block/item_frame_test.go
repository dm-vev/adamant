package block

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/block/model"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/sound"
	"github.com/go-gl/mathgl/mgl64"
)

func TestItemFramePressurePlateSupport(t *testing.T) {
	t.Parallel()

	types := []struct {
		name string
		kind PressurePlateType
	}{
		{"wood", PressurePlateType{plateWood}},
		{"stone", PressurePlateType{plateStone}},
		{"light_weighted", PressurePlateType{plateLightWeighted}},
		{"heavy_weighted", PressurePlateType{plateHeavyWeighted}},
	}
	faces := []cube.Face{cube.FaceNorth, cube.FaceSouth, cube.FaceEast, cube.FaceWest, cube.FaceUp}

	for _, tt := range types {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End, Provider: world.NopProvider{}}.New()
			t.Cleanup(func() { _ = w.Close() })

			floorPos := cube.Pos{0, 64, 0}
			platePos := cube.Pos{0, 65, 0}

			runWorld(w, func(tx *world.Tx) {
				tx.SetBlock(floorPos, Stone{}, nil)
				plate := PressurePlate{Type: tt.kind}
				if _, ok := plate.Model().(model.Empty); ok {
					t.Fatalf("pressure plate %s unexpectedly uses model.Empty", tt.name)
				}

				for _, face := range faces {
					for _, glowing := range []bool{false, true} {
						tx.SetBlock(platePos, plate, nil)
						framePos := platePos.Side(face)
						tx.SetBlock(framePos, Air{}, nil)

						ctx := &item.UseContext{CountSub: 1}
						if !(ItemFrame{Glowing: glowing}).UseOnBlock(platePos, face, mgl64.Vec3{}, tx, nil, ctx) {
							t.Fatalf("expected item frame (glowing=%v) placement on %s plate face %v to succeed", glowing, tt.name, face)
						}
						if _, ok := tx.Block(platePos).(PressurePlate); !ok {
							t.Fatalf("item frame replaced pressure plate %s at %v", tt.name, platePos)
						}
						frame, ok := tx.Block(framePos).(ItemFrame)
						if !ok {
							t.Fatalf("expected ItemFrame at %v, got %T", framePos, tx.Block(framePos))
						}
						if frame.Facing != face.Opposite() || frame.DropChance != 1.0 || frame.Glowing != glowing {
							t.Fatalf("unexpected placed frame state: %+v", frame)
						}

						frame.NeighbourUpdateTick(framePos, platePos, tx)
						if _, ok := tx.Block(framePos).(ItemFrame); !ok {
							t.Fatalf("item frame broke while supported by %s pressure plate on face %v", tt.name, face)
						}

						tx.SetBlock(platePos, Air{}, nil)
						frame.NeighbourUpdateTick(framePos, platePos, tx)
						if _, ok := tx.Block(framePos).(Air); !ok {
							t.Fatalf("expected item frame to break when %s pressure plate support was removed, got %T", tt.name, tx.Block(framePos))
						}
					}
				}
			})
		})
	}
}

func TestItemFrameRejectsEmptySupport(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End, Provider: world.NopProvider{}}.New()
	t.Cleanup(func() { _ = w.Close() })

	supportPos := cube.Pos{0, 65, 0}
	framePos := supportPos.Side(cube.FaceEast)

	runWorld(w, func(tx *world.Tx) {
		// Air support is rejected on placement.
		tx.SetBlock(supportPos, Air{}, nil)
		tx.SetBlock(framePos, Air{}, nil)
		ctx := &item.UseContext{CountSub: 1}
		if (ItemFrame{}).UseOnBlock(supportPos, cube.FaceEast, mgl64.Vec3{}, tx, nil, ctx) {
			t.Fatal("expected item frame placement against air to fail")
		}

		// Non-air model.Empty support (e.g. Torch) is rejected on placement and breaks existing frames on neighbour update.
		tx.SetBlock(cube.Pos{0, 64, 0}, Stone{}, nil)
		tx.SetBlock(supportPos, Torch{Facing: cube.FaceDown}, nil)
		tx.SetBlock(framePos, Air{}, nil)
		ctx = &item.UseContext{CountSub: 1}
		if (ItemFrame{}).UseOnBlock(supportPos, cube.FaceEast, mgl64.Vec3{}, tx, nil, ctx) {
			t.Fatal("expected item frame placement against torch (model.Empty) to fail")
		}
		if _, ok := tx.Block(framePos).(Air); !ok {
			t.Fatalf("expected %v to stay air after rejected placement, got %T", framePos, tx.Block(framePos))
		}

		tx.SetBlock(supportPos, Stone{}, nil)
		ctx = &item.UseContext{CountSub: 1}
		if !(ItemFrame{}).UseOnBlock(supportPos, cube.FaceEast, mgl64.Vec3{}, tx, nil, ctx) {
			t.Fatal("expected item frame placement against stone to succeed")
		}
		frame := tx.Block(framePos).(ItemFrame)
		tx.SetBlock(supportPos, Torch{Facing: cube.FaceDown}, nil)
		frame.NeighbourUpdateTick(framePos, supportPos, tx)
		if _, ok := tx.Block(framePos).(Air); !ok {
			t.Fatalf("expected item frame to break when support became torch (model.Empty), got %T", tx.Block(framePos))
		}
	})
}

func TestItemFrameActivateNilUser(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End, Provider: world.NopProvider{}}.New()
	t.Cleanup(func() { _ = w.Close() })

	pos := cube.Pos{0, 65, 0}
	runWorld(w, func(tx *world.Tx) {
		frame := ItemFrame{Facing: cube.FaceWest, DropChance: 1.0}
		tx.SetBlock(pos, frame, nil)
		if !frame.Activate(pos, cube.FaceEast, tx, nil, &item.UseContext{}) {
			t.Fatal("expected empty ItemFrame.Activate(nil) to return true without panicking")
		}
		if got := tx.Block(pos).(ItemFrame); !got.Item.Empty() {
			t.Fatalf("expected frame to stay empty, got %v", got.Item)
		}
	})
}

func TestItemFrameBreakSound(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		glowing   bool
		wantSound string
	}{
		{name: "regular", glowing: false, wantSound: "entity.item_frame.break"},
		{name: "glowing", glowing: true, wantSound: "entity.glow_item_frame.break"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := world.Config{Synchronous: true, RandomTickSpeed: -1, Dim: world.End, Provider: world.NopProvider{}}.New()
			t.Cleanup(func() { _ = w.Close() })

			pos := cube.Pos{0, 65, 0}
			viewer := &blockSoundRecorder{}
			loader := world.NewLoader(1, w, viewer)
			runWorld(w, func(tx *world.Tx) {
				loader.Move(tx, mgl64.Vec3{0, 65, 0})
				loader.Load(tx, 1)
				frame := ItemFrame{Facing: cube.FaceWest, DropChance: 1.0, Glowing: tc.glowing}
				tx.SetBlock(pos, frame, nil)
				breakBlock(frame, pos, tx)
			})
			t.Cleanup(func() {
				runWorld(w, func(tx *world.Tx) { loader.Close(tx) })
			})

			found := false
			for _, s := range viewer.sounds {
				if c, ok := s.(sound.Custom); ok && c.Name == tc.wantSound && c.Volume == 1 && c.Pitch == 1 {
					found = true
				}
			}
			if !found {
				t.Fatalf("glowing=%v missing sound %q (sounds=%#v)", tc.glowing, tc.wantSound, viewer.sounds)
			}
		})
	}
}
