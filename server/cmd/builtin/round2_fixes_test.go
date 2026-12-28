package builtin

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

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

func TestSetBlockAndFillAirDestroySucceed(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	defer w.Close()
	setblock := worldTestCommand("setblock", setBlockCommand{})
	fill := worldTestCommand("fill", fillCommand{}, fillReplaceCommand{})
	<-w.Exec(func(tx *world.Tx) {
		p := cube.Pos{0, 64, 0}
		tx.SetBlock(p, block.Stone{}, nil)
		out := runTestCommand(setblock, "0 64 0 minecraft:air destroy", tx)
		if out.ErrorCount() != 0 || out.Result() == 0 {
			t.Fatalf("setblock air destroy failed: errors=%v result=%d", out.Errors(), out.Result())
		}
		if !isAir(tx.Block(p)) {
			t.Fatalf("block after setblock air destroy = %v, want air", tx.Block(p))
		}
		out = runTestCommand(setblock, "0 64 0 minecraft:air destroy", tx)
		if out.ErrorCount() == 0 {
			t.Fatal("setblock air destroy on air unexpectedly succeeded")
		}

		p1, p2 := cube.Pos{2, 64, 0}, cube.Pos{3, 64, 0}
		tx.SetBlock(p1, block.Stone{}, nil)
		tx.SetBlock(p2, block.Dirt{}, nil)
		out = runTestCommand(fill, "2 64 0 3 64 0 minecraft:air destroy", tx)
		if out.ErrorCount() != 0 || out.Result() == 0 {
			t.Fatalf("fill air destroy failed: errors=%v result=%d", out.Errors(), out.Result())
		}
		if !isAir(tx.Block(p1)) || !isAir(tx.Block(p2)) {
			t.Fatalf("blocks after fill air destroy not air: %v %v", tx.Block(p1), tx.Block(p2))
		}
		if got := out.Messages()[0].String(); !strings.Contains(got, "2") {
			t.Fatalf("fill air destroy message = %q, want count 2", got)
		}
	})
}

func TestExecuteStoreIfUnlessFailureStoresZero(t *testing.T) {
	prev := commandServer
	commandServer = nil
	t.Cleanup(func() { commandServer = prev })
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	execute := cmd.New("execute", "", nil, executeCommand{})
	<-w.Exec(func(tx *world.Tx) {
		_ = tx.Block(cube.Pos{0, 64, 0})
		m := tx.World().Scoreboard()
		if err := m.AddObjective("cond", "cond", scoreboard.Dummy); err != nil {
			t.Fatal(err)
		}
		if err := m.SetScore("cond", "S", 9); err != nil {
			t.Fatal(err)
		}
		if err := m.SetScore("cond", "R", 9); err != nil {
			t.Fatal(err)
		}
		src := consoleTestSource{pos: mgl64.Vec3{0, 64, 0}, out: &cmd.Output{}}
		execute.Execute("store success score S cond if block 0 64 0 minecraft:diamond_block", src, tx)
		if v, ok := m.Score("cond", "S"); !ok || v != 0 {
			t.Fatalf("store success on failed if = %d/%v, want 0", v, ok)
		}
		execute.Execute("store result score R cond unless block 0 64 0 minecraft:air", src, tx)
		if v, ok := m.Score("cond", "R"); !ok || v != 0 {
			t.Fatalf("store result on failed unless = %d/%v, want 0", v, ok)
		}
	})
}

func TestEffectGiveInstantEffects(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1, Entities: entity.DefaultRegistry}.New()
	t.Cleanup(func() { _ = w.Close() })
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{}.New(player.Type, player.Config{Name: "InstantTarget", Position: mgl64.Vec3{0, 64, 0}})).(*player.Player)
		before := p.Health()
		if out := runTestCommand(effectTestCommand(), "give @a minecraft:instant_damage 1 0", tx); out.ErrorCount() != 0 {
			t.Fatalf("instant_damage failed: %v", out.Errors())
		}
		if p.Health() >= before {
			t.Fatalf("instant_damage did not hurt player: before=%v after=%v", before, p.Health())
		}
		before = p.Health()
		if out := runTestCommand(effectTestCommand(), "give @a minecraft:instant_health 1 0", tx); out.ErrorCount() != 0 {
			t.Fatalf("instant_health failed: %v", out.Errors())
		}
		if p.Health() <= before {
			t.Fatalf("instant_health did not heal player: before=%v after=%v", before, p.Health())
		}
		if out := runTestCommand(effectTestCommand(), "give @a minecraft:saturation 1 0", tx); out.ErrorCount() != 0 {
			t.Fatalf("saturation failed: %v", out.Errors())
		}
		if out := runTestCommand(effectTestCommand(), "give @a minecraft:instant_health infinite 0", tx); out.ErrorCount() == 0 {
			t.Fatal("instant_health infinite unexpectedly succeeded")
		}
	})
}

func TestCloneMoveWaterloggedAndDryOntoWater(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	clone := worldTestCommand("clone", cloneCommand{})
	<-w.Exec(func(tx *world.Tx) {
		// Case 1: move a waterlogged slab -> source becomes dry air, dest is waterlogged slab.
		srcWL := cube.Pos{0, 64, 0}
		dstWL := cube.Pos{5, 64, 0}
		water := block.Water{Depth: 8, Still: true}
		slab := block.Slab{Block: block.Stone{}}
		tx.SetBlock(srcWL, slab, nil)
		tx.SetLiquid(srcWL, water)
		if out := runTestCommand(clone, "0 64 0 0 64 0 5 64 0 replace move", tx); out.ErrorCount() != 0 {
			t.Fatalf("clone move waterlogged: %v", out.Errors())
		}
		if !isAir(tx.Block(srcWL)) {
			t.Fatalf("source block after move = %v, want air", tx.Block(srcWL))
		}
		if liq, has := tx.Liquid(srcWL); has {
			t.Fatalf("source liquid after move = %v, want none", liq)
		}
		if _, has := tx.Liquid(dstWL); !has {
			t.Fatal("destination waterlogged slab lost its water")
		}

		// Case 2: clone dry slab onto water -> destination slab stays dry.
		srcDry := cube.Pos{0, 64, 2}
		dstWater := cube.Pos{5, 64, 2}
		tx.SetBlock(srcDry, slab, nil)
		tx.SetBlock(dstWater, water, nil)
		if out := runTestCommand(clone, "0 64 2 0 64 2 5 64 2", tx); out.ErrorCount() != 0 {
			t.Fatalf("clone dry onto water: %v", out.Errors())
		}
		if liq, has := tx.Liquid(dstWater); has {
			t.Fatalf("dry slab cloned onto water became waterlogged: %v", liq)
		}
	})
}

type locateOriginRecordingGenerator struct {
	locateStructureGenerator
	lastOrigin cube.Pos
}

func (g *locateOriginRecordingGenerator) FindNearestMapFeature(_ string, origin cube.Pos, _ int, _ func(world.StructureLocation) bool) (world.StructureLocation, bool, error) {
	g.calls++
	g.lastOrigin = origin
	return g.location, true, nil
}

func TestLocateUsesExecutePositioned(t *testing.T) {
	gen := &locateOriginRecordingGenerator{}
	gen.location = world.StructureLocation{ID: "minecraft:village_plains", Position: cube.Pos{120, 64, -80}}
	w := world.Config{Generator: gen, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	cmd.Register(cmd.New("locate", "", nil, locateCommand{}))
	execute := cmd.New("execute", "", nil, executeCommand{})
	<-w.Exec(func(tx *world.Tx) {
		src := consoleTestSource{pos: mgl64.Vec3{0, 64, 0}, out: &cmd.Output{}}
		execute.Execute("positioned 100 70 -50 run locate structure minecraft:village_plains", src, tx)
	})
	want := cube.Pos{100, 70, -50}
	if gen.calls != 1 || gen.lastOrigin != want {
		t.Fatalf("locate calls=%d origin=%v, want 1 and %v", gen.calls, gen.lastOrigin, want)
	}
}

func TestTimeAddPreservesDaysAndNilTx(t *testing.T) {
	for name, fn := range map[string]func(*cmd.Output){
		"setValue":  func(o *cmd.Output) { (timeSetValueCommand{Value: 100}).Run(nil, o, nil) },
		"setPreset": func(o *cmd.Output) { (timeSetPresetCommand{Value: "day"}).Run(nil, o, nil) },
		"add":       func(o *cmd.Output) { (timeAddCommand{Value: 100}).Run(nil, o, nil) },
		"query":     func(o *cmd.Output) { (timeQueryCommand{Type: "day"}).Run(nil, o, nil) },
	} {
		o := &cmd.Output{}
		fn(o)
		if o.ErrorCount() == 0 {
			t.Errorf("time %s with nil tx produced no error", name)
		}
	}

	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		w.SetTime(23000)
		o := &cmd.Output{}
		(timeAddCommand{Value: 2000}).Run(nil, o, tx)
		if o.ErrorCount() != 0 {
			t.Fatalf("time add failed: %v", o.Errors())
		}
		if got := w.Time(); got != 25000 {
			t.Fatalf("time after add = %d, want 25000 (day counter preserved)", got)
		}
		q := &cmd.Output{}
		(timeQueryCommand{Type: "day"}).Run(nil, q, tx)
		if q.Result() != 1 {
			t.Fatalf("time query day = %d, want 1", q.Result())
		}
		o = &cmd.Output{}
		(timeAddCommand{Value: -30000}).Run(nil, o, tx)
		if w.Time() != 0 {
			t.Fatalf("time after negative underflow = %d, want 0", w.Time())
		}
		o = &cmd.Output{}
		(timeAddCommand{Value: math.MaxInt}).Run(nil, o, tx)
		if w.Time() != math.MaxInt {
			t.Fatalf("time after overflow add = %d, want %d", w.Time(), math.MaxInt)
		}
		_ = time.Second
	})
}
