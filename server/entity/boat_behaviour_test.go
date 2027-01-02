package entity

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestBoatTickPreservesPendingMovement(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	<-w.Exec(func(tx *world.Tx) {
		opts := world.EntitySpawnOpts{Position: mgl64.Vec3{8, 64, 8}}
		boat := tx.AddEntity(NewBoat(opts, 0)).(*Boat)
		first := boat.base().Tick(boat.Ent, tx)
		defer first.Send()
		pos, vel := first.Position(), first.Velocity()

		// A second tick before Send must not overwrite the first tick's result.
		second := boat.base().Tick(boat.Ent, tx)
		defer second.Send()
		if first == second || first.Position() != pos || first.Velocity() != vel {
			t.Error("second tick overwrote a pending movement")
		}
	})
}

func TestBoatGroundFrictionAveragesFootprint(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	handle := NewBoat(world.EntitySpawnOpts{Position: mgl64.Vec3{1, 1, 1}}, 0)
	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(handle)
		for x := 0; x < 2; x++ {
			for z := 0; z < 2; z++ {
				var surface world.Block = block.Cobblestone{}
				if x == 0 {
					surface = block.Ice{}
				}
				tx.SetBlock(cube.Pos{x, 0, z}, surface, nil)
			}
		}
		boatEntity, _ := handle.Entity(tx)
		boat := boatEntity.(*Boat)
		if got, want := boat.base().groundFriction(tx, boat.Ent), 0.79; math.Abs(got-want) > 1e-9 {
			t.Fatalf("ground friction = %v, want %v", got, want)
		}
	})
}

func TestBoatGroundFrictionInWater(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	handle := NewBoat(world.EntitySpawnOpts{}, 0)
	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(handle)
		boatEntity, _ := handle.Entity(tx)
		boat := boatEntity.(*Boat)
		boat.base().inWater = true
		if got, want := boat.base().groundFriction(tx, boat.Ent), 0.9; got != want {
			t.Fatalf("water friction = %v, want %v", got, want)
		}
	})
}

func TestControlledBoatTurnKeepsInputYaw(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	boatHandle := NewBoat(world.EntitySpawnOpts{Velocity: mgl64.Vec3{0.2, 0, 0}}, 0)
	passengerHandle := NewCow(world.EntitySpawnOpts{})
	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(boatHandle)
		tx.AddEntity(passengerHandle)
		boatEntity, _ := boatHandle.Entity(tx)
		boat := boatEntity.(*Boat)
		behaviour := boat.base()
		behaviour.passengers[0] = passengerHandle
		behaviour.SetVehicleInput(1, 0)

		movement := behaviour.Tick(boat.Ent, tx)
		defer movement.Send()
		if got, want := boat.Rotation(), (cube.Rotation{-0.6, 0}); math.Abs(got.Yaw()-want.Yaw()) > 1e-6 || got.Pitch() != want.Pitch() {
			t.Fatalf("controlled boat rotation = %v, want %v", got, want)
		}
	})
}

func TestBoatPassengerSeatHeight(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	pos := mgl64.Vec3{0, 4, 0}
	boatHandle := NewBoat(world.EntitySpawnOpts{Position: pos}, 0)
	passengerHandle := world.EntitySpawnOpts{Position: pos}.New(seatTestRiderType{}, seatTestRiderConfig{})
	<-w.Exec(func(tx *world.Tx) {
		tx.AddEntity(boatHandle)
		tx.AddEntity(passengerHandle)
		boatEntity, _ := boatHandle.Entity(tx)
		passenger, _ := passengerHandle.Entity(tx)
		rider := passenger.(*seatTestRider)
		boat := boatEntity.(*Boat)
		behaviour := boat.base()
		behaviour.passengers[0] = passengerHandle
		behaviour.updatePassengers(boat.Ent, tx)

		rim := boat.Position()[1] + entityBoatType.BBox(boat).Max()[1]
		eyeY := passenger.Position()[1] + rider.EyeHeight()
		if passenger.Position()[1] <= rim || eyeY <= rim {
			t.Fatalf("passenger base/eye = %v/%v, want above boat rim %v", passenger.Position()[1], eyeY, rim)
		}
	})
}

type seatTestRiderConfig struct{}

func (seatTestRiderConfig) Apply(*world.EntityData) {}

type seatTestRiderType struct{}

func (seatTestRiderType) Open(_ *world.Tx, h *world.EntityHandle, data *world.EntityData) world.Entity {
	return &seatTestRider{h: h, data: data}
}
func (seatTestRiderType) EncodeEntity() string                        { return "test:rider" }
func (seatTestRiderType) BBox(world.Entity) cube.BBox                 { return cube.BBox{} }
func (seatTestRiderType) DecodeNBT(map[string]any, *world.EntityData) {}
func (seatTestRiderType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

type seatTestRider struct {
	h    *world.EntityHandle
	data *world.EntityData
}

func (r *seatTestRider) H() *world.EntityHandle            { return r.h }
func (r *seatTestRider) Position() mgl64.Vec3              { return r.data.Pos }
func (r *seatTestRider) Rotation() cube.Rotation           { return r.data.Rot }
func (r *seatTestRider) EyeHeight() float64                { return 1.62 }
func (r *seatTestRider) Close() error                      { return nil }
func (r *seatTestRider) Move(pos mgl64.Vec3, _, _ float64) { r.data.Pos = r.data.Pos.Add(pos) }

func TestBoatNBTRoundTrip(t *testing.T) {
	t.Parallel()
	data := &world.EntityData{Data: boatBehaviourConfig{Variant: 8}.New()}
	nbt := entityBoatType.EncodeNBT(data)
	decoded := new(world.EntityData)
	entityBoatType.DecodeNBT(nbt, decoded)
	if got := decoded.Data.(*boatBehaviour).variant; nbt["Variant"] != int32(8) || got != 8 {
		t.Fatalf("boat variant round trip: nbt=%v variant=%d", nbt, got)
	}
}

func TestChestBoatNBTRoundTrip(t *testing.T) {
	t.Parallel()
	behaviour := chestBoatConf.New()
	behaviour.variant = 9
	_ = behaviour.inv.SetItem(26, item.NewStack(item.Diamond{}, 3))
	nbt := entityChestBoatType.EncodeNBT(&world.EntityData{Data: behaviour})
	decoded := new(world.EntityData)
	entityChestBoatType.DecodeNBT(nbt, decoded)
	got := decoded.Data.(*ChestBoatBehaviour)
	stack, _ := got.inv.Item(26)
	if got.variant != 9 || stack.Count() != 3 {
		t.Fatalf("chest boat round trip: variant=%d stack=%v nbt=%v", got.variant, stack, nbt)
	}
}

// TestBoatReseatsRidersAsTheySit checks riders take Bedrock's boat seats:
// a lone rider sits centred, a second rider moves the first forward and
// sits behind it, and turning sideways depends on the rider's family.
func TestBoatReseatsRidersAsTheySit(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	pos := mgl64.Vec3{0, 4, 0}
	boatHandle := NewBoat(world.EntitySpawnOpts{Position: pos}, 0)
	skeletonHandle := NewSkeleton(world.EntitySpawnOpts{Position: pos})
	cowHandle := NewCow(world.EntitySpawnOpts{Position: pos})
	<-w.Exec(func(tx *world.Tx) {
		boat := tx.AddEntity(boatHandle).(*Boat)
		skeleton := tx.AddEntity(skeletonHandle).(interface {
			world.Entity
			RiderSeat() world.RiderSeat
		})
		cow := tx.AddEntity(cowHandle).(interface {
			world.Entity
			RiderSeat() world.RiderSeat
		})
		centre := world.RiderSeat{Position: mgl64.Vec3{0, -0.2, 0}, LockRotation: true, LockRotationDegrees: 90, RotateRider: true, RotateRiderDegrees: -90}
		if !boat.Mount(tx, skeleton) {
			t.Fatal("skeleton did not mount the boat")
		}
		if got := skeleton.RiderSeat(); got != centre {
			t.Fatalf("lone rider seat = %+v, want %+v", got, centre)
		}
		if !boat.Mount(tx, cow) {
			t.Fatal("cow did not mount the boat")
		}
		front := world.RiderSeat{Position: mgl64.Vec3{0.2, -0.2, 0}, LockRotation: true, LockRotationDegrees: 90, RotateRider: true, RotateRiderDegrees: -90}
		back := world.RiderSeat{Position: mgl64.Vec3{-0.6, -0.2, 0}, LockRotation: true, LockRotationDegrees: 90, RotateRider: true}
		if got := skeleton.RiderSeat(); got != front {
			t.Fatalf("first of two riders seat = %+v, want %+v", got, front)
		}
		if got := cow.RiderSeat(); got != back {
			t.Fatalf("second of two riders seat = %+v, want %+v", got, back)
		}
		boat.Dismount(tx, cow)
		if got := skeleton.RiderSeat(); got != centre {
			t.Fatalf("rider left alone seat = %+v, want %+v", got, centre)
		}
	})
}

func TestBoatClientMoveVehicleAcceptsAndRejectsInvalidMoves(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	start := mgl64.Vec3{2.5, 63.0, 2.5}
	boatHandle := NewBoat(world.EntitySpawnOpts{Position: start}, 0)
	riderHandle := world.EntitySpawnOpts{Position: start}.New(seatTestRiderType{}, seatTestRiderConfig{})
	<-w.Exec(func(tx *world.Tx) {
		for x := 0; x < 16; x++ {
			for z := 0; z < 16; z++ {
				tx.SetBlock(cube.Pos{x, 62, z}, block.Water{Still: true, Depth: 8}, nil)
			}
		}
		// Place a solid stone wall at x = 8, y = 63.
		for z := 0; z < 16; z++ {
			tx.SetBlock(cube.Pos{8, 63, z}, block.Stone{}, nil)
		}
		// Place a lily pad at (5, 63, 2) which boats should pass cleanly.
		tx.SetBlock(cube.Pos{5, 63, 2}, block.LilyPad{}, nil)

		boat := tx.AddEntity(boatHandle).(*Boat)
		rider := tx.AddEntity(riderHandle).(*seatTestRider)
		if !boat.Mount(tx, rider) {
			t.Fatal("rider failed to mount boat")
		}

		// Valid move across water (including over a lily pad) is accepted.
		target := mgl64.Vec3{5.0, 62.9, 2.5}
		gotPos, gotRot, ok := boat.ClientMoveVehicle(tx, target, cube.Rotation{90, 0}, false)
		if !ok || gotPos != target || gotRot.Yaw() != 90 {
			t.Fatalf("valid ClientMoveVehicle = (%v, %v, %v), want (%v, 90, true)", gotPos, gotRot, ok, target)
		}
		// Ticking the boat while client-controlled keeps the exact client position.
		mv := boat.base().Tick(boat.Ent, tx)
		defer mv.Send()
		if boat.Position() != target {
			t.Fatalf("boat drifted after Tick while client-controlled: got %v, want %v", boat.Position(), target)
		}
		if math.Abs(rider.Position()[0]-target[0]) > 1e-6 || math.Abs(rider.Position()[2]-target[2]) > 1e-6 {
			t.Fatalf("rider did not follow boat: got %v, want xz=%v", rider.Position(), target)
		}

		// Moving > 10 blocks in one tick is rejected and returns authoritative position.
		authPos, _, ok := boat.ClientMoveVehicle(tx, target.Add(mgl64.Vec3{15, 0, 0}), cube.Rotation{90, 0}, false)
		if ok || authPos != target {
			t.Fatalf("too-fast move = (%v, %v), want (%v, false)", authPos, ok, target)
		}

		// Moving directly into a solid stone wall is rejected.
		wallPos := mgl64.Vec3{8.0, 63.0, 2.5}
		authPos, _, ok = boat.ClientMoveVehicle(tx, wallPos, cube.Rotation{90, 0}, false)
		if ok || authPos != target {
			t.Fatalf("solid wall clip move = (%v, %v), want (%v, false)", authPos, ok, target)
		}
	})
}

func TestBoatPaddleStateAndWaterSplashdown(t *testing.T) {
	t.Parallel()
	w := world.Config{Synchronous: true}.New()
	defer w.Close()

	start := mgl64.Vec3{4.5, 63 + 8.0/9, 4.5}
	boatHandle := NewBoat(world.EntitySpawnOpts{Position: start}, 0)
	riderHandle := world.EntitySpawnOpts{Position: start}.New(seatTestRiderType{}, seatTestRiderConfig{})
	<-w.Exec(func(tx *world.Tx) {
		for x := 0; x < 10; x++ {
			for z := 0; z < 10; z++ {
				tx.SetBlock(cube.Pos{x, 62, z}, block.Stone{}, nil)
				tx.SetBlock(cube.Pos{x, 63, z}, block.Water{Still: true, Depth: 8}, nil)
			}
		}
		boat := tx.AddEntity(boatHandle).(*Boat)
		rider := tx.AddEntity(riderHandle).(*seatTestRider)

		// Boat placed on water settles without plunging deep underwater and stays mountable.
		for range 30 {
			mv := boat.base().Tick(boat.Ent, tx)
			mv.Send()
			if boat.Position()[1] < 63.4 {
				t.Fatalf("boat plunged too deep on water splashdown: y=%v", boat.Position()[1])
			}
		}
		if !boat.Mount(tx, rider) {
			t.Fatal("rider could not mount floating boat")
		}

		boat.SetPaddleState(tx, true, false)
		if !boat.base().PaddleLeft() || boat.base().PaddleRight() {
			t.Fatalf("paddle state = (%v, %v), want (true, false)", boat.base().PaddleLeft(), boat.base().PaddleRight())
		}
		_, _, ok := boat.ClientMoveVehicle(tx, boat.Position().Add(mgl64.Vec3{0.2, 0, 0}), cube.Rotation{0, 0}, false)
		if !ok {
			t.Fatal("client move failed")
		}
		mv := boat.base().Tick(boat.Ent, tx)
		mv.Send()
		if boat.base().RowTimeLeft() <= 0 || boat.base().RowTimeRight() != 0 {
			t.Fatalf("row times = (%v, %v), want (>0, 0)", boat.base().RowTimeLeft(), boat.base().RowTimeRight())
		}
	})
}
