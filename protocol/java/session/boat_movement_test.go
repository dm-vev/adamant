package session

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/net/java"
	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func decodeBoatTestPacket(id int32, body []byte) v777.Packet {
	r := java.NewReader(body)
	var pk v777.Packet
	switch id {
	case v777.PlayS2CSetPassengers:
		pk = new(v777.PlayS2CSetPassengersPacket)
	case v777.PlayS2CPlayerPosition:
		pk = new(v777.PlayS2CPlayerPositionPacket)
	case v777.PlayS2CMoveVehicle:
		pk = new(v777.PlayS2CMoveVehiclePacket)
	case v777.PlayS2CMoveEntityPos:
		pk = new(v777.PlayS2CMoveEntityPosPacket)
	case v777.PlayS2CMoveEntityPosRot:
		pk = new(v777.PlayS2CMoveEntityPosRotPacket)
	case v777.PlayS2CMoveEntityRot:
		pk = new(v777.PlayS2CMoveEntityRotPacket)
	case v777.PlayS2CEntityPositionSync:
		pk = new(v777.PlayS2CEntityPositionSyncPacket)
	case v777.PlayS2CSetEntityMotion:
		pk = new(v777.PlayS2CSetEntityMotionPacket)
	default:
		return nil
	}
	pk.Decode(r)
	if r.Err() != nil {
		return nil
	}
	return pk
}

func TestJavaBoatMoveVehiclePaddleAndDismount(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })

	driverSess, driverPkts := newRawPacketSession(t, decodeBoatTestPacket)
	viewerSess, viewerPkts := newRawPacketSession(t, decodeBoatTestPacket)

	var (
		playerH *world.EntityHandle
		boatH   *world.EntityHandle
		boatID  int32
	)
	<-w.Exec(func(tx *world.Tx) {
		for x := -4; x <= 24; x++ {
			for z := -4; z <= 8; z++ {
				tx.SetBlock(cube.Pos{x, 62, z}, block.Stone{}, nil)
				tx.SetBlock(cube.Pos{x, 63, z}, block.Water{Still: true, Depth: 8}, nil)
			}
		}
		start := mgl64.Vec3{1.5, 64.0, 1.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: start, ID: uuid.New()}.New(player.Type, player.Config{
			Position: start,
			GameMode: world.GameModeSurvival,
			Client:   driverSess,
		})).(*player.Player)
		playerH = p.H()
		driverSess.ent = playerH
		driverSess.chunkRadius.Store(2)
		driverSess.initChunkLoader(tx, start)
		driverSess.chunkLoader.Load(tx, 200)
		t.Cleanup(func() {
			<-w.Exec(func(tx *world.Tx) { driverSess.closeChunkLoader(tx) })
		})

		viewerLoader := world.NewLoader(2, w, viewerSess)
		viewerLoader.Move(tx, start)
		viewerLoader.Load(tx, 200)
		t.Cleanup(func() {
			<-w.Exec(func(tx *world.Tx) { viewerLoader.Close(tx) })
		})
	})
	w.AdvanceTick()
	<-w.Exec(func(tx *world.Tx) {
		pEnt, _ := playerH.Entity(tx)
		p := pEnt.(*player.Player)
		boat := tx.AddEntity(entity.NewBoat(world.EntitySpawnOpts{Position: mgl64.Vec3{2.5, 63.6, 1.5}}, 0)).(*entity.Boat)
		boatH = boat.H()
		var ok bool
		boatID, ok = driverSess.lookupEntityID(boatH)
		if !ok {
			t.Fatal("boat not tracked by driver session")
		}
		if !boat.Mount(tx, p) {
			t.Fatal("player failed to mount boat")
		}
	})
	driverSess.flushPendingNow(t)
	viewerSess.flushPendingNow(t)
	_ = driverPkts.drain()
	_ = viewerPkts.drain()

	// Paddle boat packet updates Java boat entity metadata (indices 11 and 12).
	<-w.Exec(func(tx *world.Tx) {
		pEnt, _ := playerH.Entity(tx)
		bEnt, _ := boatH.Entity(tx)
		if err := driverSess.dispatchPlayPacket(&v777.PlayC2SPaddleBoatPacket{Left: true, Right: false}, tx, pEnt.(Controllable)); err != nil {
			t.Fatalf("dispatch PlayC2SPaddleBoatPacket: %v", err)
		}
		meta := driverSess.buildEntityMetadata(bEnt)
		left, okL := findMetaEntry(meta, 11)
		right, okR := findMetaEntry(meta, 12)
		if !okL || left.Serializer != v777.SerBoolean || left.Value != true {
			t.Fatalf("boat paddle left metadata = (%+v, %v), want SerBoolean true", left, okL)
		}
		if !okR || right.Serializer != v777.SerBoolean || right.Value != false {
			t.Fatalf("boat paddle right metadata = (%+v, %v), want SerBoolean false", right, okR)
		}
	})

	// Sail 10 blocks across water using PlayC2SMoveVehiclePacket, ticking each step.
	var finalPos mgl64.Vec3
	for step := 1; step <= 20; step++ {
		finalPos = mgl64.Vec3{2.5 + float64(step)*0.5, 63.6, 1.5}
		<-w.Exec(func(tx *world.Tx) {
			pEnt, _ := playerH.Entity(tx)
			err := driverSess.dispatchPlayPacket(&v777.PlayC2SMoveVehiclePacket{
				PosRot: v777.PositionAndRotation{
					Pos: v777.Vec3{X: finalPos[0], Y: finalPos[1], Z: finalPos[2]},
					Yaw: 270,
				},
				OnGround: false,
			}, tx, pEnt.(Controllable))
			if err != nil {
				t.Fatalf("step %d: dispatch PlayC2SMoveVehiclePacket: %v", step, err)
			}
		})
		w.AdvanceTick()
	}
	driverSess.flushPendingNow(t)
	viewerSess.flushPendingNow(t)

	// Driver must NOT receive self-teleports or echoed vehicle movement/motion packets.
	for _, pk := range driverPkts.drain() {
		switch p := pk.(type) {
		case *v777.PlayS2CPlayerPositionPacket:
			t.Fatalf("driver received unexpected PlayS2CPlayerPositionPacket while riding: %+v", p)
		case *v777.PlayS2CMoveVehiclePacket:
			t.Fatalf("driver received unexpected PlayS2CMoveVehiclePacket on valid move: %+v", p)
		case *v777.PlayS2CSetEntityMotionPacket:
			if p.EntityID == boatID {
				t.Fatalf("driver received echoed PlayS2CSetEntityMotionPacket for own boat: %+v", p)
			}
		case *v777.PlayS2CMoveEntityPosPacket:
			if p.EntityID == boatID {
				t.Fatalf("driver received echoed PlayS2CMoveEntityPosPacket for own boat: %+v", p)
			}
		case *v777.PlayS2CMoveEntityPosRotPacket:
			if p.EntityID == boatID {
				t.Fatalf("driver received echoed PlayS2CMoveEntityPosRotPacket for own boat: %+v", p)
			}
		case *v777.PlayS2CEntityPositionSyncPacket:
			if p.EntityID == boatID {
				t.Fatalf("driver received echoed PlayS2CEntityPositionSyncPacket for own boat: %+v", p)
			}
		}
	}

	// Non-driving observer MUST receive boat movement updates.
	var viewerSawBoatMove bool
	for _, pk := range viewerPkts.drain() {
		switch pk.(type) {
		case *v777.PlayS2CMoveEntityPosPacket, *v777.PlayS2CMoveEntityPosRotPacket, *v777.PlayS2CEntityPositionSyncPacket:
			viewerSawBoatMove = true
		}
	}
	if !viewerSawBoatMove {
		t.Fatal("non-driving viewer did not receive boat movement packets")
	}

	// Rejected vehicle move (>10 blocks jump) MUST send PlayS2CMoveVehiclePacket correction.
	<-w.Exec(func(tx *world.Tx) {
		pEnt, _ := playerH.Entity(tx)
		err := driverSess.dispatchPlayPacket(&v777.PlayC2SMoveVehiclePacket{
			PosRot: v777.PositionAndRotation{
				Pos: v777.Vec3{X: finalPos[0] + 50, Y: finalPos[1], Z: finalPos[2]},
				Yaw: 270,
			},
		}, tx, pEnt.(Controllable))
		if err != nil {
			t.Fatalf("dispatch rejected PlayC2SMoveVehiclePacket: %v", err)
		}
	})
	driverSess.flushPendingNow(t)
	var sawCorrection bool
	for _, pk := range driverPkts.drain() {
		if mv, ok := pk.(*v777.PlayS2CMoveVehiclePacket); ok {
			if math.Abs(mv.PosRot.Pos.X-finalPos[0]) < 1e-6 && math.Abs(mv.PosRot.Pos.Z-finalPos[2]) < 1e-6 {
				sawCorrection = true
			}
		}
	}
	if !sawCorrection {
		t.Fatal("rejected PlayC2SMoveVehiclePacket did not send PlayS2CMoveVehiclePacket correction")
	}

	// Dismount via Shift and walk nearby: neither player nor boat teleports back.
	<-w.Exec(func(tx *world.Tx) {
		pEnt, _ := playerH.Entity(tx)
		bEnt, _ := boatH.Entity(tx)
		c := pEnt.(Controllable)
		if err := driverSess.dispatchPlayPacket(&v777.PlayC2SPlayerInputPacket{Flags: v777.InputShift}, tx, c); err != nil {
			t.Fatalf("dismount input: %v", err)
		}
		walkPos := finalPos.Add(mgl64.Vec3{0.5, 0.5, 0.5})
		if err := driverSess.dispatchPlayPacket(&v777.PlayC2SMovePlayerPosPacket{
			X: walkPos[0], Y: walkPos[1], Z: walkPos[2],
		}, tx, c); err != nil {
			t.Fatalf("post-dismount move: %v", err)
		}
		if pEnt.Position().Sub(walkPos).Len() > 1e-6 {
			t.Fatalf("player position after dismount = %v, want %v", pEnt.Position(), walkPos)
		}
		if bEnt.Position().Sub(finalPos).Len() > 1e-6 {
			t.Fatalf("boat position after dismount = %v, want %v", bEnt.Position(), finalPos)
		}
	})
	driverSess.flushPendingNow(t)
	for _, pk := range driverPkts.drain() {
		if tp, ok := pk.(*v777.PlayS2CPlayerPositionPacket); ok {
			t.Fatalf("player was teleported back after dismount: %+v", tp)
		}
	}
}
