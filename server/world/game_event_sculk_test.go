package world_test

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestGameEventSculkSensorAcrossChunkBoundary(t *testing.T) {
	w := world.Config{Synchronous: true}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		pos, wall := cube.Pos{-1, 64, 0}, cube.Pos{3, 64, 0}
		origin := mgl64.Vec3{7.5, 64.5, 0.5}
		sensor := block.NewSculkSensor()
		tx.SetBlock(pos, sensor, nil)
		data := sensor.VibrationData()
		tx.EmitGameEvent(world.GameEventStep, origin, world.GameEventContext{Sneaking: true})
		tx.EmitGameEvent(world.GameEventStep, origin.Add(mgl64.Vec3{1, 0, 0}), world.GameEventContext{})
		if data.Selector.HasCandidate {
			t.Fatal("sneaking or out-of-range event reached sensor")
		}
		tx.SetBlock(wall, block.Wool{}, nil)
		tx.EmitGameEvent(world.GameEventStep, origin, world.GameEventContext{})
		if data.Selector.HasCandidate {
			t.Fatal("wool did not occlude event")
		}
		tx.SetBlock(wall, nil, nil)
		tx.EmitGameEvent(world.GameEventStep, origin, world.GameEventContext{})
		if !data.Selector.HasCandidate || data.Selector.Candidate.Distance != 8 {
			t.Fatal("unobstructed event at radius 8 did not reach sensor")
		}
		tx.SetBlock(pos, nil, nil)
		data.Selector.StartOver()
		tx.EmitGameEvent(world.GameEventStep, origin, world.GameEventContext{})
		if data.Selector.HasCandidate {
			t.Fatal("removed sensor received another event")
		}
	})
}
