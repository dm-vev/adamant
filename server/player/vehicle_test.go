package player

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/client/clienttest"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// vehicleRecord is what a test vehicle was asked to do, and how it answers.
type vehicleRecord struct {
	controls, dashes, jumps bool

	strafe, forward  float64
	steered, jumping bool
	dashedBy         world.Entity
	rideJumps        int
	dismounted       []world.Entity
}

// vehicleType opens test vehicles that record into rec: vehicles that take
// every input of a rider if full is set, none otherwise.
type vehicleType struct {
	rec  *vehicleRecord
	full bool
}

func (t vehicleType) Open(_ *world.Tx, handle *world.EntityHandle, data *world.EntityData) world.Entity {
	base := inertVehicle{handle: handle, data: data}
	if t.full {
		return &fullVehicle{inertVehicle: base, rec: t.rec}
	}
	return &base
}
func (vehicleType) EncodeEntity() string                        { return "dragonfly:test_vehicle" }
func (vehicleType) BBox(world.Entity) cube.BBox                 { return cube.Box(-.5, 0, -.5, .5, 1, .5) }
func (vehicleType) DecodeNBT(map[string]any, *world.EntityData) {}
func (vehicleType) EncodeNBT(*world.EntityData) map[string]any  { return nil }

// vehicleConfig configures nothing of a test vehicle.
type vehicleConfig struct{}

func (vehicleConfig) Apply(*world.EntityData) {}

// inertVehicle is a vehicle that takes no input of its riders.
type inertVehicle struct {
	handle *world.EntityHandle
	data   *world.EntityData
}

func (v *inertVehicle) Close() error            { return nil }
func (v *inertVehicle) H() *world.EntityHandle  { return v.handle }
func (v *inertVehicle) Position() mgl64.Vec3    { return v.data.Pos }
func (v *inertVehicle) Rotation() cube.Rotation { return v.data.Rot }

// fullVehicle is a vehicle that takes every input of its riders.
type fullVehicle struct {
	inertVehicle
	rec *vehicleRecord
}

func (v *fullVehicle) SetVehicleInput(strafe, forward float64) {
	v.rec.strafe, v.rec.forward, v.rec.steered = strafe, forward, true
}
func (v *fullVehicle) SetVehicleJumping(jumping bool)    { v.rec.jumping = jumping }
func (v *fullVehicle) ControlsVehicle(world.Entity) bool { return v.rec.controls }
func (v *fullVehicle) Dash(_ *world.Tx, rider world.Entity) bool {
	v.rec.dashedBy = rider
	return v.rec.dashes
}
func (v *fullVehicle) RideJump() bool {
	v.rec.rideJumps++
	return v.rec.jumps
}
func (v *fullVehicle) Dismount(_ *world.Tx, passenger world.Entity) {
	v.rec.dismounted = append(v.rec.dismounted, passenger)
}

// ride makes p ride a new test vehicle of t in tx and returns it.
func ride(tx *world.Tx, p *Player, t vehicleType) world.Entity {
	e := tx.AddEntity(world.EntitySpawnOpts{Position: p.Position(), ID: uuid.New()}.New(t, vehicleConfig{}))
	p.SetRiding(e.H())
	return e
}

func TestPlayerSteersNothingWhenNotRiding(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		if p.SteerVehicle(1, 1, true) || p.DashVehicle() || p.RideJump() || p.DismountVehicle() {
			t.Fatal("a player riding nothing steered, dashed, jumped or dismounted")
		}
	})
}

func TestPlayerSteersVehicle(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		rec := &vehicleRecord{controls: true, dashes: true, jumps: true}
		v := ride(tx, p, vehicleType{rec: rec, full: true})
		if !p.SteerVehicle(0.25, -1, true) {
			t.Fatal("SteerVehicle reported the player rides nothing")
		}
		if !rec.steered || rec.strafe != 0.25 || rec.forward != -1 || !rec.jumping {
			t.Fatalf("the vehicle got %+v, want strafe 0.25, forward -1 and a jump", rec)
		}
		if !p.DashVehicle() || rec.dashedBy != world.Entity(p) {
			t.Fatal("the vehicle did not dash for the player")
		}
		if !p.RideJump() || rec.rideJumps != 1 {
			t.Fatal("the vehicle did not jump")
		}
		if !p.DismountVehicle() || len(rec.dismounted) != 1 || rec.dismounted[0] != world.Entity(p) {
			t.Fatalf("DismountVehicle let off %v, want the player", rec.dismounted)
		}
		p.LeaveVehicle(v)
		if len(rec.dismounted) != 2 {
			t.Fatal("LeaveVehicle did not dismount the player")
		}

		rec.dashes, rec.jumps = false, false
		if p.DashVehicle() || p.RideJump() {
			t.Fatal("DashVehicle or RideJump reported what the vehicle refused")
		}
	})
}

func TestPlayerSteersOnlyWhatItControls(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		rec := &vehicleRecord{}
		ride(tx, p, vehicleType{rec: rec, full: true})
		if !p.SteerVehicle(1, 1, true) {
			t.Fatal("SteerVehicle reported the player rides nothing")
		}
		if rec.steered || rec.jumping {
			t.Fatalf("a passenger that does not control the vehicle steered it: %+v", rec)
		}
	})
}

func TestPlayerRidesInertVehicle(t *testing.T) {
	w, _ := clientTestWorld(t)
	withClientPlayer(t, w, nil, func(tx *world.Tx, p *Player) {
		v := ride(tx, p, vehicleType{})
		if !p.SteerVehicle(1, 1, false) {
			t.Fatal("SteerVehicle reported the player rides nothing")
		}
		if p.DashVehicle() || p.RideJump() || p.DismountVehicle() {
			t.Fatal("a vehicle without the inputs dashed, jumped or let the player off")
		}
		p.LeaveVehicle(v)

		// A vehicle gone from the world clears the stale riding handle so
		// the player is not stuck unable to move.
		tx.RemoveEntity(v)
		if p.SteerVehicle(1, 1, false) || p.Riding() != nil {
			t.Fatal("the player kept riding a vehicle gone from the world")
		}
		p.SetRiding(v.H())
		if p.DismountVehicle() || p.Riding() != nil {
			t.Fatal("DismountVehicle kept a stale riding handle for a vehicle gone from the world")
		}
	})
}

func TestRidingBoatDoesNotSendSelfMoveOrRubberbandOnDismount(t *testing.T) {
	w, _ := clientTestWorld(t)
	rec := clienttest.New()
	var (
		playerH *world.EntityHandle
		boatH   *world.EntityHandle
	)
	<-w.Exec(func(tx *world.Tx) {
		for x := -4; x <= 28; x++ {
			for z := -4; z <= 8; z++ {
				tx.SetBlock(cube.Pos{x, 98, z}, block.Stone{}, nil)
				tx.SetBlock(cube.Pos{x, 99, z}, block.Water{Still: true, Depth: 8}, nil)
			}
		}
		start := mgl64.Vec3{0.5, 100, 0.5}
		playerH = tx.AddEntity(world.EntitySpawnOpts{Position: start, ID: uuid.New()}.New(Type, Config{
			Position: start,
			GameMode: world.GameModeSurvival,
			Client:   rec,
		})).H()
		boatH = tx.AddEntity(entity.NewBoat(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, 99.6, 0.5}}, 0)).H()
		pEntity, _ := playerH.Entity(tx)
		bEntity, _ := boatH.Entity(tx)
		p := pEntity.(*Player)
		b := bEntity.(*entity.Boat)
		if !b.Mount(tx, p) {
			t.Fatal("player did not mount boat")
		}
		rec.Reset()
	})

	// Sail 20 blocks forward across water via MoveVehicle, ticking every step.
	for step := 1; step <= 40; step++ {
		target := mgl64.Vec3{2.5 + float64(step)*0.5, 99.6, 0.5}
		<-w.Exec(func(tx *world.Tx) {
			pEntity, _ := playerH.Entity(tx)
			p := pEntity.(*Player)
			gotPos, _, ok := p.MoveVehicle(target, cube.Rotation{270, 0}, false)
			if !ok || gotPos != target {
				t.Fatalf("step %d: MoveVehicle = (%v, %v), want (%v, true)", step, gotPos, ok, target)
			}
		})
		w.AdvanceTick()
	}

	// Self must never have received ViewEntityMove, ViewEntityTeleport, or CorrectMove while riding.
	for _, call := range rec.Calls() {
		switch call.Method {
		case "ViewEntityMove", "ViewEntityTeleport", "CorrectMove":
			if len(call.Args) > 0 {
				if e, ok := call.Args[0].(world.Entity); ok && e.H() == playerH {
					t.Fatalf("riding player received self %s while sailing boat", call.Method)
				}
			}
		}
	}

	// Dismount at the new location and take a step nearby: must NOT rubberband back!
	<-w.Exec(func(tx *world.Tx) {
		pEntity, _ := playerH.Entity(tx)
		bEntity, _ := boatH.Entity(tx)
		p := pEntity.(*Player)
		b := bEntity.(*entity.Boat)

		wantBoat := mgl64.Vec3{22.5, 99.6, 0.5}
		if b.Position().Sub(wantBoat).Len() > 1e-6 {
			t.Fatalf("boat position = %v, want %v", b.Position(), wantBoat)
		}
		if !p.DismountVehicle() {
			t.Fatal("DismountVehicle failed")
		}
		dismountPos := wantBoat.Add(mgl64.Vec3{0.5, 0.5, 0.5})
		if res := p.ClientMove(client.Move{Position: dismountPos}); res != client.MoveApplied {
			t.Fatalf("first move after dismount = %v, want MoveApplied", res)
		}
		if math.Abs(p.Position()[0]-dismountPos[0]) > 1e-6 {
			t.Fatalf("player position after dismount = %v, want %v", p.Position(), dismountPos)
		}
	})
}

func TestVehicleClearsStaleCrossWorldHandle(t *testing.T) {
	w1 := world.Config{Synchronous: true, Dim: world.Overworld}.New()
	w2 := world.Config{Synchronous: true, Dim: world.Nether}.New()
	t.Cleanup(func() {
		_ = w2.Close()
		_ = w1.Close()
	})
	var boatHandle *world.EntityHandle
	<-w1.Exec(func(tx *world.Tx) {
		boatHandle = tx.AddEntity(entity.NewBoat(world.EntitySpawnOpts{Position: mgl64.Vec3{0.5, 65, 0.5}}, 0)).H()
	})
	<-w2.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, 70, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		p.SetRiding(boatHandle)
		if p.SteerVehicle(1, 1, false) {
			t.Fatal("SteerVehicle returned true for cross-world vehicle handle")
		}
		if p.Riding() != nil {
			t.Fatalf("SteerVehicle left stale Riding handle: %v", p.Riding())
		}
		p.SetRiding(boatHandle)
		if p.DismountVehicle() {
			t.Fatal("DismountVehicle returned true for cross-world vehicle handle")
		}
		if p.Riding() != nil {
			t.Fatalf("DismountVehicle left stale Riding handle: %v", p.Riding())
		}
	})
}

func TestKillDismountsRider(t *testing.T) {
	w := tickBenchmarkWorld(t)
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{0.5, tickBenchmarkGround, 0.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})).(*Player)
		boat := tx.AddEntity(entity.NewBoat(world.EntitySpawnOpts{Position: pos}, 0))
		p.SetRiding(boat.H())
		p.kill(entity.VoidDamageSource{})
		if p.Riding() != nil {
			t.Fatalf("kill left stale Riding handle: %v", p.Riding())
		}
	})
}

func TestTeleportToWorldCleansUpBedAndRiding(t *testing.T) {
	w1 := world.Config{Synchronous: true, Dim: world.Overworld}.New()
	w2 := world.Config{Synchronous: true, Dim: world.Nether}.New()
	t.Cleanup(func() {
		_ = w2.Close()
		_ = w1.Close()
	})
	var bedHead cube.Pos
	var h *world.EntityHandle
	<-w1.Exec(func(tx *world.Tx) {
		w1.SetTime(18000)
		pos := mgl64.Vec3{0.5, 65, 0.5}
		h = world.EntitySpawnOpts{Position: pos}.New(Type, Config{Position: pos, GameMode: world.GameModeSurvival, Client: clienttest.New()})
		p := tx.AddEntity(h).(*Player)
		bedHead = sleepInBed(t, tx, p, block.Bed{Facing: cube.North})
		if !tx.Block(bedHead).(block.Bed).Occupied {
			t.Fatal("expected bed head to be occupied")
		}
		boat := tx.AddEntity(entity.NewBoat(world.EntitySpawnOpts{Position: pos}, 0))
		p.SetRiding(boat.H())
		p.TeleportToWorld(tx, w2, mgl64.Vec3{2.5, 70, 2.5})
	})
	<-w1.Exec(func(tx *world.Tx) {
		if tx.Block(bedHead).(block.Bed).Occupied {
			t.Fatal("TeleportToWorld left bed permanently occupied")
		}
	})
	<-w2.Exec(func(tx *world.Tx) {
		ent, ok := h.Entity(tx)
		if !ok {
			t.Fatal("player did not arrive in destination world")
		}
		p := ent.(*Player)
		if p.Riding() != nil {
			t.Fatalf("TeleportToWorld left stale cross-world Riding handle: %v", p.Riding())
		}
		_ = p.Close()
	})
}
