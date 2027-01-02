package builtin

import (
	"math"
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func TestTeleportInvalidSelectorsAndNumbers(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	tp := teleportTestCommand()
	<-w.Exec(func(tx *world.Tx) {
		start := mgl64.Vec3{2, 64, 3}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: start}.New(player.Type, player.Config{
			Name: "Mover", Position: start, GameMode: world.GameModeCreative,
		})).(*player.Player)
		rot := p.Rotation()
		for _, args := range []string{
			"Mover Missing", "Mover @a", "Mover @e[limit=2]", "Missing 4 70 6",
			"@s 4 70 6", "Mover @s", "Mover 4 70 6 facing entity @s",
			"Mover 4 70 6 facing entity Missing", "Mover 4 70 6 facing entity @a",
			"Mover NaN 70 6", "Mover 4 -Inf 6", "Mover 4 70 6 Inf 10", "Mover 4 70 6 10 NaN",
		} {
			if out := runTestCommand(tp, args, tx); out.Success() || out.Result() != 0 {
				t.Errorf("tp %q unexpectedly succeeded", args)
			}
			if p.Position() != start || p.Rotation() != rot {
				t.Fatalf("tp %q moved or turned the player", args)
			}
		}
		for _, args := range []string{"Mover 4 70 6 90 90", "Mover 4 70 6 -90 -90"} {
			out := runTestCommand(tp, args, tx)
			if !out.Success() || out.Result() != 1 || math.Abs(p.Rotation().Pitch()) != 90 {
				t.Errorf("tp %q: rotation %v, result %d, errors %v", args, p.Rotation(), out.Result(), out.Errors())
			}
		}
	})
}

func TestTeleportSpawnpointExecutionDimension(t *testing.T) {
	overworld := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	nether := world.Config{Dim: world.Nether, Synchronous: true, RandomTickSpeed: -1}.New()
	defer overworld.Close()
	defer nether.Close()
	spawnpoint := cmd.New("spawnpoint", "", nil, spawnpointCommand{})
	<-overworld.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{1.5, 64, -2.5}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: pos}.New(player.Type, player.Config{
			Name: "Mover", Position: pos, GameMode: world.GameModeCreative,
		})).(*player.Player)
		for _, tc := range []struct {
			args string
			want cube.Pos
			dim  world.Dimension
		}{
			{"@s 7 70 9", cube.Pos{7, 70, 9}, world.Nether},
			{"@s", cube.Pos{1, 64, -3}, world.Overworld},
		} {
			out := &cmd.Output{}
			src := cmd.WithContext(consoleTestSource{out: out}, cmd.ExecutionContext{
				Executor: p, ExecutorHandle: p.H(), Position: pos, World: nether,
			})
			spawnpoint.Execute(tc.args, src, tx)
			data := p.Data()
			if !out.Success() || !data.HasRespawnPoint || data.RespawnDimension != tc.dim || data.RespawnPosition != tc.want {
				t.Errorf("spawnpoint %q = %v in %v, want %v in %v, errors %v", tc.args, data.RespawnPosition, data.RespawnDimension, tc.want, tc.dim, out.Errors())
			}
		}
	})
}

func TestTeleportSpreadBounds(t *testing.T) {
	if !validSpreadBounds(mgl64.Vec3{}, maxSpreadRange-1, maxSpreadRange) {
		t.Fatal("spread rejected the inclusive maximum range")
	}
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if validSpreadBounds(mgl64.Vec3{value, 0, 0}, 1, 10) || validSpreadBounds(mgl64.Vec3{0, 0, value}, 1, 10) ||
			validSpreadBounds(mgl64.Vec3{}, value, 10) || validSpreadBounds(mgl64.Vec3{}, 1, value) {
			t.Errorf("spread accepted %v", value)
		}
	}
}

func TestTeleportPositionLimits(t *testing.T) {
	for axis, limit := range []float64{30_000_000, 20_000_000, 30_000_000} {
		for _, n := range []float64{-limit, math.Nextafter(limit, 0)} {
			var pos mgl64.Vec3
			pos[axis] = n
			if !validTeleportPosition(pos) {
				t.Errorf("rejected position just inside the world: %v", pos)
			}
		}
		for _, n := range []float64{math.Nextafter(-limit, math.Inf(-1)), limit, math.MaxFloat64, math.NaN(), math.Inf(-1), math.Inf(1)} {
			var pos mgl64.Vec3
			pos[axis] = n
			if validTeleportPosition(pos) {
				t.Errorf("accepted position outside the world: %v", pos)
			}
		}
	}
	if !validSpreadBounds(mgl64.Vec3{-29_999_990, 0, 0}, 1, 10) ||
		validSpreadBounds(mgl64.Vec3{-29_999_991, 0, 0}, 1, 10) ||
		validSpreadBounds(mgl64.Vec3{0, 0, 29_999_990}, 1, 10) {
		t.Error("spread square ignores inclusive lower or exclusive upper edge")
	}
}

func TestTeleportInvalidDestinationDoesNotTransferOrRotate(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	nether := world.Config{Dim: world.Nether, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	defer nether.Close()
	<-w.Exec(func(tx *world.Tx) {
		start := mgl64.Vec3{1, 70, 3}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: start}.New(player.Type, player.Config{
			Name: "Mover", Position: start, GameMode: world.GameModeCreative,
		})).(*player.Player)
		rot, handle := p.Rotation(), p.H()
		src := cmd.WithContext(consoleTestSource{}, cmd.ExecutionContext{
			Executor: p, ExecutorHandle: handle, Position: start, World: nether,
		})
		targets, err := cmd.ParseEntities("@s", src)
		if err != nil {
			t.Fatal(err)
		}
		check := func(c cmd.Runnable) {
			t.Helper()
			out := &cmd.Output{}
			c.Run(src, out, tx)
			if out.Success() || out.Result() != 0 {
				t.Errorf("%T unexpectedly succeeded", c)
			}
			if handle.World() != w || p.Position() != start || p.Rotation() != rot {
				t.Fatalf("%T changed player state before rejection", c)
			}
		}
		valid := mgl64.Vec3{4, 80, 6}
		for _, n := range []float64{math.NaN(), math.Inf(-1), math.Inf(1)} {
			check(teleportRotationCommand{Targets: targets, Position: valid, Yaw: n})
			check(teleportRotationCommand{Targets: targets, Position: valid, Pitch: n})
			check(teleportFacingPositionCommand{Targets: targets, Position: valid, LookAt: mgl64.Vec3{n, 0, 0}})
			check(teleportPositionCommand{Targets: targets, Position: mgl64.Vec3{1, n, 0}})
		}
		check(teleportSelfPositionCommand{Position: mgl64.Vec3{0, 70, 30_000_000}})
		check(teleportRotationCommand{Targets: targets, Position: mgl64.Vec3{-30_000_001, 70, 0}, Yaw: 45})
		check(teleportFacingPositionCommand{Targets: targets, Position: valid, LookAt: mgl64.Vec3{0, 20_000_000, 0}})
	})
}

func TestTeleportClampsPitchBeforeMovement(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	tp := teleportTestCommand()
	<-w.Exec(func(tx *world.Tx) {
		start := mgl64.Vec3{2, 64, 3}
		p := tx.AddEntity(world.EntitySpawnOpts{Position: start}.New(player.Type, player.Config{
			Name: "Mover", Position: start, GameMode: world.GameModeCreative,
		})).(*player.Player)
		for _, tc := range []struct {
			args  string
			pitch float64
		}{
			{"Mover 4 70 6 45 90.01", 90},
			{"Mover 4 70 6 45 -90.01", -90},
			{"Mover 4 70 6 45 720", 90},
			{"Mover 4 70 6 45 -720", -90},
			{"Mover 4 70 6 45 12.5", 12.5},
		} {
			out := runTestCommand(tp, tc.args, tx)
			if !out.Success() || p.Rotation() != (cube.Rotation{45, tc.pitch}) || p.Position() != (mgl64.Vec3{4, 70, 6}) {
				t.Errorf("tp %q: position %v, rotation %v, errors %v", tc.args, p.Position(), p.Rotation(), out.Errors())
			}
		}
		spawn := cmd.New("spawnpoint", "", nil, spawnpointCommand{})
		out := runTestCommand(spawn, "Mover 30000000 70 6", tx)
		if out.Success() || p.Data().HasRespawnPoint {
			t.Error("invalid respawn position was stored")
		}
	})
}
