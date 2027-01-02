package builtin

import (
	"testing"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
	"github.com/dm-vev/adamant/server/world/chunk"
	"github.com/go-gl/mathgl/mgl64"
)

type locateStructureGenerator struct {
	location   world.StructureLocation
	lastOrigin cube.Pos
	calls      int
	biomeCalls int
}

func (g *locateStructureGenerator) GenerateChunk(world.ChunkPos, *chunk.Chunk, world.GenerationContext) world.GenerationResult {
	return world.GenerationResult{}
}
func (*locateStructureGenerator) DefaultSpawn(world.Dimension) cube.Pos { return cube.Pos{0, 64, 0} }
func (g *locateStructureGenerator) FindNearestMapFeature(_ string, origin cube.Pos, _ int, _ func(world.StructureLocation) bool) (world.StructureLocation, bool, error) {
	g.calls++
	g.lastOrigin = origin
	return g.location, true, nil
}
func (g *locateStructureGenerator) FindStructureAt(_ string, _ cube.Pos) (world.StructureLocation, bool, error) {
	return g.location, true, nil
}
func (g *locateStructureGenerator) BiomeAt(int32, int32, int32) string {
	g.biomeCalls++
	return "minecraft:plains"
}

func TestLocateBiomeCommandUsesGeneratorSource(t *testing.T) {
	generator := &locateStructureGenerator{}
	w := world.Config{Generator: generator, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		(locateCommand{Kind: "biome", Target: "plains"}).Run(nil, &cmd.Output{}, tx)
	})
	if generator.biomeCalls == 0 {
		t.Fatal("biome locate did not sample generator source")
	}
}

func TestLocateStructureCommandUsesWorldStructureLocator(t *testing.T) {
	generator := &locateStructureGenerator{location: world.StructureLocation{ID: "minecraft:village_plains", Position: cube.Pos{40, 70, -24}}}
	w := world.Config{Generator: generator, Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()
	<-w.Exec(func(tx *world.Tx) {
		(locateCommand{Kind: "structure", Target: "minecraft:village_plains"}).Run(nil, &cmd.Output{}, tx)
	})
	if generator.calls != 1 {
		t.Fatalf("structure lookup calls=%d, want 1", generator.calls)
	}
}

func TestLocateUsesExecutePositioned(t *testing.T) {
	gen := &locateStructureGenerator{}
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
