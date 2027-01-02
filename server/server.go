package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dm-vev/adamant/net/metrics"
	"github.com/dm-vev/adamant/server/audit"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/event"
	_ "github.com/dm-vev/adamant/server/item" // Imported for maintaining correct initialisation order.
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/world"
)

// Server implements a Dragonfly server. It runs the main server loop and
// handles the connections of players trying to join the server.
type Server struct {
	conf Config

	once sync.Once
	// done closes once Listen has registered all the workers Close waits for.
	doneOnce sync.Once
	done     chan struct{}
	closeErr error
	started  atomic.Pointer[time.Time]
	// closing is set as the server begins to close, when it is no longer
	// ready for players.
	closing atomic.Bool
	// clock, if not nil, is the clock of the probes of health, for tests.
	clock func() time.Time

	world *world.World
	// dimensions holds the loaded dimensions keyed by their identifiers.
	dimensions       map[world.Dimension]*world.World
	defaultDimension world.Dimension

	whitelist *Whitelist
	operators *operatorsList
	bans      *banList
	// roles is permissions.json, the roles of players.
	roles       *roleList
	roleLimiter roleRequestLimiter
	// audit is the audit log, nil if the server keeps none.
	audit *audit.Log
	// commandLevels are the levels of [Permissions.Commands] by the names
	// of the commands, which Listen resolves.
	commandLevels atomic.Pointer[map[string]cmd.Level]
	// known are the accounts the server has seen join, if it is keyed by
	// XUID.
	known       *knownPlayers
	idleTimeout atomic.Int64
	idleStop    chan struct{}
	listeners   []Listener
	// listenersPending is set while New creates the listeners one after the
	// other, so that the first, asked before the last exists, does not read
	// srv.listeners.
	listenersPending atomic.Bool
	// services are the services of the Config that started.
	services []Service
	// listening holds, for each listener, whether its accept loop runs.
	listening []atomic.Bool
	incoming  chan incoming

	// metrics is the registry of the metrics of the server, and stats what
	// it counts of itself for them.
	metrics *metrics.Registry
	stats   serverStats
	events  event.Bus

	// players holds the players online.
	players players
	// playersSkipped is set once Players(tx) skipped a player of another
	// world, which it warns of once.
	playersSkipped atomic.Bool
	// checkpoints saves the worlds and the players at one instant, and
	// playersInWorld is set if the player provider keeps the records of
	// players in the world provider's database, which then commits them
	// with the worlds at each checkpoint.
	playersInWorld bool
	// playerSaves orders the saves of each player.
	checkpoints checkpointer
	playerSaves playerSaves
	// backups makes the backups of the server, one at a time.
	backups backups
	// pwg is a sync.WaitGroup used to wait for all players to be disconnected
	// before server shutdown, so that their data is saved properly.
	pwg sync.WaitGroup
	// wg waits for the listeners, their joins and the idle timeout loop.
	wg sync.WaitGroup
}

// New creates a Server using a default Config. The Server's worlds are created
// and connections from the Server's listeners may be accepted by calling
// Server.Listen() and Server.Accept() afterwards.
func New() *Server {
	var conf Config
	return conf.New()
}

// Listen starts running the server's listeners. Connections will be accepted
// until the listeners are closed using a call to Close. Once Listen is called,
// players may be accepted using Server.Accept().
func (srv *Server) Listen() {
	// A problem of the config found only now, as a level set for a command
	// that no one registered, panics before the server starts.
	srv.resolveCommandLevels()
	t := time.Now()
	if !srv.started.CompareAndSwap(nil, &t) {
		panic("start server: already started")
	}
	defer close(srv.listenDone())

	info, _ := debug.ReadBuildInfo()
	if info == nil {
		info = &debug.BuildInfo{GoVersion: "N/A", Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "N/A"}}}
	}
	revision := ""
	for _, set := range info.Settings {
		if set.Key == "vcs.revision" {
			revision = set.Value
		}
	}

	primary, joinable := srv.GameVersions()
	srv.conf.Log.Info("Dragonfly server started.", "mc-version", primary, "clients", strings.Join(joinable, ", "), "go-version", info.GoVersion, "commit", revision)
	srv.startServices()
	srv.startListening()
	srv.wg.Go(srv.idleTimeoutLoop)
	go srv.checkpoints.run(srv.conf.SaveInterval)
	go srv.backups.run()
}

// World returns the server's standard world. Players will be spawned in this
// world and this world will be read from and written to when the world is
// edited. The default world may be configured to any supported dimension.
func (srv *Server) World() *world.World {
	return srv.world
}

// Events returns the server-wide prioritized event bus.
func (srv *Server) Events() *event.Bus {
	if srv == nil {
		return nil
	}
	return &srv.events
}

// PlayerProvider returns the configured player.Provider storing player data.
func (srv *Server) PlayerProvider() player.Provider {
	if srv == nil {
		return nil
	}
	return srv.conf.PlayerProvider
}

// StartTime returns the time the server started listening for connections.
func (srv *Server) StartTime() time.Time {
	if t := srv.started.Load(); t != nil {
		return *t
	}
	return time.Time{}
}

// Nether returns the nether world of the server. Players are transported to it
// when entering a nether portal in the world returned by the World method.
func (srv *Server) Nether() *world.World {
	return srv.dimensions[world.Nether]
}

// End returns the end world of the server. Players are transported to it when
// entering an end portal in the world returned by the World method.
func (srv *Server) End() *world.World {
	return srv.dimensions[world.End]
}

// Chat returns the chat of the server. Players joining the server subscribe to
// this chat and write their chat messages to it.
func (srv *Server) Chat() *chat.Chat {
	if srv.conf.Chat == nil {
		return chat.Global
	}
	return srv.conf.Chat
}

// CloseOnProgramEnd closes the server right before the program ends, so that
// all data of the server are saved properly: on SIGINT or SIGTERM. Once the
// server closed, by them or otherwise, it no longer catches them, and the
// goroutine that waited for them ends.
func (srv *Server) CloseOnProgramEnd() {
	c := make(chan os.Signal, 2)
	signal.Notify(c, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		defer signal.Stop(c)
		defer srv.recoverGoroutine("CloseOnProgramEnd")
		select {
		case <-c:
		case <-srv.idleStop:
			// The server closes.
			return
		}
		if err := srv.Close(); err != nil {
			srv.conf.Log.Error("close server: " + err.Error())
		}
	}()
}

// Close stops accepting players, saves the server and ends Accept. Concurrent
// calls wait for the same shutdown. Close panics if Listen has not started.
func (srv *Server) Close() error {
	if srv.started.Load() == nil {
		panic("server not yet running")
	}
	srv.once.Do(srv.close)
	return srv.closeErr
}

// close stops the server, storing player and world data to disk.
func (srv *Server) close() {
	var errs []error
	srv.closing.Store(true)
	close(srv.idleStop)
	// A service may request shutdown while Listen is still starting other
	// services. Wait for all additions to wg before closing the listeners.
	<-srv.listenDone()

	srv.conf.Log.Debug("Closing listeners...")
	for _, l := range srv.listeners {
		if err := l.Close(); err != nil {
			srv.conf.Log.Error("Close listener: " + err.Error())
			errs = append(errs, fmt.Errorf("close listener: %w", err))
		}
	}
	srv.wg.Wait()

	// A backup running is cancelled, and deletes what it wrote, before the
	// players leave and the last checkpoint is saved.
	srv.backups.close()

	srv.conf.Log.Debug("Disconnecting players...")
	for p := range srv.Players(nil) {
		p.Disconnect(srv.conf.ShutdownMessage.F().Text(p.Locale()))
	}
	srv.pwg.Wait()

	// The players saved as they left: the last checkpoint saves the worlds
	// before they close, and level.dat with them.
	srv.checkpoints.close()
	srv.conf.Log.Debug("Saving checkpoint...")
	if err := srv.checkpoints.checkpoint(context.Background(), "close"); err != nil {
		srv.conf.Log.Error("Final checkpoint: " + err.Error())
		errs = append(errs, fmt.Errorf("final checkpoint: %w", err))
	}

	srv.conf.Log.Debug("Closing worlds...")
	closed := make(map[*world.World]struct{})
	for _, w := range srv.dimensions {
		if w == nil {
			continue
		}
		if _, ok := closed[w]; ok {
			continue
		}
		if err := w.Close(); err != nil {
			srv.conf.Log.Error(fmt.Sprintf("Close dimension %v: ", w.Dimension()) + err.Error())
			errs = append(errs, fmt.Errorf("close dimension %v: %w", w.Dimension(), err))
		}
		closed[w] = struct{}{}
	}

	srv.conf.Log.Debug("Closing player provider...")
	if err := srv.conf.PlayerProvider.Close(); err != nil {
		srv.conf.Log.Error("Close player provider: " + err.Error())
		errs = append(errs, fmt.Errorf("close player provider: %w", err))
	}
	if err := srv.known.close(); err != nil {
		srv.conf.Log.Error("Write the known players: " + err.Error())
		errs = append(errs, fmt.Errorf("write known players: %w", err))
	}

	srv.conf.Log.Debug("Closing services...")
	srv.closeServices()
	srv.closeAudit()
	srv.closeErr = errors.Join(errs...)
	// All senders have exited and the final save is complete. Accept may
	// now return, including when it is the main loop of the program.
	srv.conf.Log.Info("Server closed.", "uptime", time.Since(srv.StartTime()).String())
	close(srv.incoming)
}

// listenDone lets shutdown wait for Listen even if the request arrives
// immediately after the start time is published.
func (srv *Server) listenDone() chan struct{} {
	srv.doneOnce.Do(func() { srv.done = make(chan struct{}) })
	return srv.done
}

// listen makes the Server listen for the joins of clients from the Listener
// passed. This may be used to listen for players on different interfaces.
// Note that the maximum player count of additional Listeners added is not
// enforced automatically. The limit must be enforced by the Listener.
func (srv *Server) listen(i int, l Listener) {
	wg := new(sync.WaitGroup)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		if r := recover(); r != nil {
			srv.conf.Log.Error("listener accept loop panicked", "listener", i, "panic", r, "stack", string(debug.Stack()))
		}
		srv.listening[i].Store(false)
		// Cancel the context so that any Join.Start is cancelled
		// rapidly.
		cancel()
		// First wait until all connections that are being handled are done
		// inserting the player into the channel. Afterwards, when we're
		// sure no more values will be inserted in the players channel, we
		// can return so the player channel can be closed.
		wg.Wait()
		srv.wg.Done()
	}()
	for {
		j, err := l.Accept()
		if err != nil {
			return
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					srv.conf.Log.Error("player join panicked", "panic", r, "stack", string(debug.Stack()))
				}
			}()
			srv.join(ctx, j)
		}()
	}
}

// startListening starts one accept loop per listener.
func (srv *Server) startListening() {
	srv.wg.Add(len(srv.listeners))
	for i, l := range srv.listeners {
		srv.listening[i].Store(true)
		go srv.listen(i, l)
	}
}
