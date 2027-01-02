package builtin

import (
	"testing"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

type executeTestSource struct{ position mgl64.Vec3 }

func (s executeTestSource) Position() mgl64.Vec3        { return s.position }
func (executeTestSource) SendCommandOutput(*cmd.Output) {}

type executeContextProbe struct{}

var executeContextProbeResult cmd.ExecutionContext

func (executeContextProbe) Run(src cmd.Source, _ *cmd.Output, _ *world.Tx) {
	executeContextProbeResult, _ = cmd.ExecutionContextOf(src)
}

func TestExecuteAsAtAndIfBlock(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	const probeName = "_execute_context_probe_"
	cmd.Register(cmd.New(probeName, "test probe", nil, executeContextProbe{}))
	<-w.Exec(func(tx *world.Tx) {
		pos := mgl64.Vec3{2.5, 65, -3.5}
		target := tx.AddEntity(entity.NewCow(world.EntitySpawnOpts{Position: pos}))
		source := executeTestSource{position: mgl64.Vec3{0, 64, 0}}
		out := &cmd.Output{}
		cmd.New("execute", "execute", nil, executeCommand{}).Execute("as @e at @s run "+probeName, source, tx)
		if executeContextProbeResult.Executor == nil || executeContextProbeResult.Executor.H() != target.H() || executeContextProbeResult.Position != pos {
			t.Fatalf("execute as/at context = executor %v at %v; want entity at %v", executeContextProbeResult.Executor, executeContextProbeResult.Position, pos)
		}
		stone, _ := world.BlockByName("minecraft:stone", nil)
		tx.SetBlock(cube.Pos{0, 64, 0}, stone, nil)
		executeContextProbeResult = cmd.ExecutionContext{}
		cmd.New("execute", "execute", nil, executeCommand{}).Execute("if block 0 64 0 minecraft:stone run "+probeName, source, tx)
		if out.ErrorCount() != 0 {
			t.Fatalf("execute if block errors: %v", out.Errors())
		}
		if executeContextProbeResult.Position != source.position {
			t.Fatalf("if block run position=%v, want %v", executeContextProbeResult.Position, source.position)
		}
		executeContextProbeResult = cmd.ExecutionContext{Position: mgl64.Vec3{9, 9, 9}}
		cmd.New("execute", "execute", nil, executeCommand{}).Execute("if block 0 64 0 minecraft:dirt run "+probeName, source, tx)
		if executeContextProbeResult.Position != (mgl64.Vec3{9, 9, 9}) {
			t.Fatal("execute if block ran despite a mismatched block")
		}
	})
}

func TestExecuteIfBlockAndBlocksBannerAndBeehiveNoPanic(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	execute := cmd.New("execute", "", nil, executeCommand{})
	<-w.Exec(func(tx *world.Tx) {
		p1 := cube.Pos{0, 64, 0}
		p2 := cube.Pos{1, 64, 0}
		d1 := cube.Pos{4, 64, 0}
		d2 := cube.Pos{5, 64, 0}
		tx.SetBlock(p1, block.Banner{Colour: item.ColourRed()}, nil)
		tx.SetBlock(d1, block.Banner{Colour: item.ColourRed()}, nil)
		tx.SetBlock(p2, block.Beehive{Facing: cube.North}, nil)
		tx.SetBlock(d2, block.Beehive{Facing: cube.North}, nil)

		out := &cmd.Output{}
		execute.Execute("if block 0 64 0 minecraft:red_banner[rotation=0]", consoleTestSource{out: out}, tx)
		if out.ErrorCount() != 0 || out.Result() != 1 {
			t.Fatalf("if block red_banner: errors=%v result=%d", out.Errors(), out.Result())
		}
		out = &cmd.Output{}
		execute.Execute("if block 1 64 0 minecraft:beehive[facing=north]", consoleTestSource{out: out}, tx)
		if out.ErrorCount() != 0 || out.Result() != 1 {
			t.Fatalf("if block beehive: errors=%v result=%d", out.Errors(), out.Result())
		}
		out = &cmd.Output{}
		execute.Execute("if blocks 0 64 0 1 64 0 4 64 0 all", consoleTestSource{out: out}, tx)
		if out.ErrorCount() != 0 || out.Result() != 2 {
			t.Fatalf("if blocks banner/beehive: errors=%v result=%d", out.Errors(), out.Result())
		}
	})
}
