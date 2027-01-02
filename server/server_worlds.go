package server

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/net/metrics"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/world"
)

// chooseDefaultDimension returns the default dimension of the configuration,
// or the first enabled one if it is disabled. It panics if none is enabled.
func (conf Config) chooseDefaultDimension() world.Dimension {
	defaultDim := conf.DefaultDimension
	if defaultDim == nil {
		defaultDim = world.Overworld
	}
	if conf.dimensionDisabled(defaultDim) {
		if fallback, ok := conf.firstEnabledDimension(); ok {
			conf.Log.Warn("Default dimension disabled, falling back.", "default", strings.ToLower(fmt.Sprint(defaultDim)), "fallback", strings.ToLower(fmt.Sprint(fallback)))
			defaultDim = fallback
		} else {
			panic("config: at least one dimension must remain enabled")
		}
	}
	return defaultDim
}

// createWorlds creates the world of the default dimension and then the worlds
// of the other dimensions that are enabled.
func (srv *Server) createWorlds(defaultDim world.Dimension) {
	conf := srv.conf
	srv.defaultDimension = defaultDim

	srv.world = srv.createWorld(defaultDim)
	srv.dimensions[defaultDim] = srv.world

	for _, dim := range []world.Dimension{world.Overworld, world.Nether, world.End} {
		if dim == defaultDim {
			continue
		}
		if conf.dimensionDisabled(dim) {
			conf.Log.Info("Skipping dimension load: dimension disabled", "dimension", strings.ToLower(fmt.Sprint(dim)))
			continue
		}
		srv.dimensions[dim] = srv.createWorld(dim)
	}
	// Command selectors may run concurrently as soon as the map is published.
	cmd.SetWorlds(serverWorlds{srv: srv})
}

func (conf Config) portalDisabledMessage(dim world.Dimension) string {
	if conf.PortalDisabledMessage == "" {
		return ""
	}
	name := fmt.Sprint(dim)
	if strings.Contains(conf.PortalDisabledMessage, "%s") {
		return strings.ReplaceAll(conf.PortalDisabledMessage, "%s", name)
	}
	return fmt.Sprintf("%s (%s)", conf.PortalDisabledMessage, name)
}

func (conf Config) dimensionDisabled(dim world.Dimension) bool {
	switch dim {
	case world.Overworld:
		return conf.DisableOverworld
	case world.Nether:
		return conf.DisableNether
	case world.End:
		return conf.DisableEnd
	}
	return false
}

func (conf Config) firstEnabledDimension() (world.Dimension, bool) {
	for _, dim := range []world.Dimension{world.Overworld, world.Nether, world.End} {
		if !conf.dimensionDisabled(dim) {
			return dim, true
		}
	}
	return nil, false
}

// dimension returns a world by a dimension passed.
func (srv *Server) dimension(dimension world.Dimension) *world.World {
	if w := srv.dimensions[dimension]; w != nil {
		return w
	}
	return srv.world
}

// setGeneratorLog gives gen, if it logs, the logger of the dimension scoped
// to the generator. It is set before the world is made, so that no chunk is
// generated before it is.
func setGeneratorLog(gen world.Generator, logger *slog.Logger) {
	if g, ok := gen.(interface{ SetLog(*slog.Logger) }); ok {
		g.SetLog(logging.Sub(logger, logging.Generator))
	}
}

// createWorld loads a world with a specific dimension using the provider set
// in the Config. The nether and end dimensions point to the worlds that players
// are moved to when passing through the respective portals.
func (srv *Server) createWorld(dim world.Dimension) *world.World {
	logger := srv.conf.Log.With("dimension", dimensionLabel(dim))
	faults, countFault := srv.stats.faultCounter()
	logger.Debug("Loading dimension...")

	gen := srv.conf.Generator(dim, srv.conf.OverworldSeed)
	setGeneratorLog(gen, logger)
	sourceDim := dim
	conf := world.Config{
		Log:                 logger,
		Dim:                 dim,
		Provider:            srv.conf.WorldProvider,
		Seed:                srv.conf.OverworldSeed,
		Generator:           gen,
		GeneratorProfile:    srv.conf.GeneratorProfile,
		GeneratorWorkers:    srv.conf.GeneratorWorkers,
		GeneratorQueueSize:  srv.conf.GeneratorQueueSize,
		Regions:             srv.conf.Regions,
		RandomTickSpeed:     srv.conf.RandomTickSpeed,
		ReadOnly:            srv.conf.ReadOnlyWorld,
		SaveChunks:          srv.conf.SaveChunks,
		SaveInterval:        -1, // The checkpoints of the server save the world.
		StagingLimit:        srv.conf.StagingLimit,
		StagingFull:         srv.checkpoints.stagingFull,
		ChunkUnloadInterval: srv.conf.ChunkUnloadInterval,
		Entities:            srv.conf.Entities,
		Blocks:              srv.conf.Blocks,
		PortalDestination: func(target world.Dimension) *world.World {
			resolved := target
			if target == world.Nether && sourceDim == world.Nether {
				resolved = world.Overworld
			}
			if srv.conf.dimensionDisabled(resolved) {
				return nil
			}
			if dest, ok := srv.dimensions[resolved]; ok && dest != nil {
				return dest
			}
			if srv.world != nil && srv.world.Dimension() == resolved {
				return srv.world
			}
			return nil
		},
		PortalDisabledMessage: func(target world.Dimension) string {
			resolved := target
			if target == world.Nether && sourceDim == world.Nether {
				resolved = world.Overworld
			}
			if srv.conf.dimensionDisabled(resolved) {
				return srv.conf.portalDisabledMessage(resolved)
			}
			return ""
		},
		DefaultWorld: func() *world.World {
			return srv.world
		},
		Fatal: srv.crash,
		Fault: countFault,
	}
	w := conf.New()
	srv.stats.faultsMu.Lock()
	if srv.stats.faults == nil {
		srv.stats.faults = map[*world.World]*[world.FaultFatal + 1]metrics.Counter{}
	}
	srv.stats.faults[w] = faults
	srv.stats.faultsMu.Unlock()
	if binder, ok := gen.(interface{ BindWorld(*world.World) }); ok {
		binder.BindWorld(w)
	}
	logger.Info("Opened dimension.", "name", w.Name())
	return w
}

// serverWorlds exposes a Server's loaded worlds and online players to the cmd
// package so selectors can resolve across worlds without waiting.
type serverWorlds struct{ srv *Server }

// Worlds returns the server's loaded worlds in Java's search order: overworld
// first, followed by the default world (if different), nether, and end.
func (w serverWorlds) Worlds() []*world.World {
	var out []*world.World
	add := func(wr *world.World) {
		if wr != nil && !slices.Contains(out, wr) {
			out = append(out, wr)
		}
	}
	add(w.srv.dimensions[world.Overworld])
	add(w.srv.World())
	add(w.srv.Nether())
	add(w.srv.End())
	return out
}

// Online returns the handles of all online players in join order without waiting.
func (w serverWorlds) Online() []*world.EntityHandle {
	return w.srv.players.handles()
}

// PlayerByName finds an online player by name, in any case.
func (w serverWorlds) PlayerByName(name string) (*world.EntityHandle, bool) {
	return w.srv.PlayerByName(name)
}
