package server

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dm-vev/adamant/net/metrics"
	"github.com/dm-vev/adamant/server/audit"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/identity"
	_ "github.com/dm-vev/adamant/server/item" // Imported for maintaining correct initialisation order.
	"github.com/dm-vev/adamant/server/logging"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/player/chat"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// Server implements a Dragonfly server. It runs the main server loop and
// handles the connections of players trying to join the server.
type Server struct {
	conf Config

	once     sync.Once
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
	// wg is used to wait for all Listeners to be closed and their respective
	// goroutines to be finished.
	wg sync.WaitGroup
}

// incoming holds data of a player that is connecting to the server.
type incoming struct {
	conf player.Config
	c    client.Joining
	p    *onlinePlayer
	w    *world.World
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
	srv.initDone()
	t := time.Now()
	if !srv.started.CompareAndSwap(nil, &t) {
		panic("start server: already started")
	}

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
	go srv.wait()
	go srv.idleTimeoutLoop()
	go srv.checkpoints.run(srv.conf.SaveInterval)
	go srv.backups.run()
}

// Accept accepts incoming players into the server, returning an iterator that
// yields players that join the server while blocking otherwise. The iterator
// returned ends when the Server is closed using a call to Close. The loop body
// runs on the player's world owner: blocking there stalls that world, and
// world.Call, world.CallEntity, world.CallRef, Task.Wait and Players(nil) fail
// there with world.ErrOwnerWait. Players returned are only valid within the block of the
// for loop used to iterate over them. Use p.H() with player.Do for work that
// outlives the loop body:
//
//	for p := range srv.Accept() {
//	  // p is valid here
//	  go func() {
//	    // p is no longer valid here
//	  }()
//	}
//	// p is no longer valid here
func (srv *Server) Accept() iter.Seq[*player.Player] {
	return func(yield func(*player.Player) bool) {
		for {
			inc, ok := <-srv.incoming
			if !ok {
				return
			}
			srv.players.add(inc.p)
			if srv.closing.Load() {
				srv.players.remove(inc.p.handle.UUID())
				srv.pwg.Done()
				_ = inc.p.handle.Close()
				inc.c.Disconnect(srv.conf.ShutdownMessage.F().Text(inc.conf.Locale))
				inc.c.CloseConnection()
				srv.players.roster.Unlist(inc.c)
				continue
			}

			ret, err := world.Call(context.Background(), inc.w, func(tx *world.Tx) (bool, error) {
				p := tx.AddEntity(inc.p.handle).(*player.Player)
				inc.c.Spawn(p, tx)
				srv.welcome(p)
				srv.emitJoin(tx, p)
				return !yield(p), nil
			})
			if err != nil {
				srv.players.remove(inc.p.handle.UUID())
				srv.pwg.Done()
				// Join failed before spawn: the entity was never added, so close
				// the orphaned handle and fully tear the client down (Disconnect
				// only tells the client; CloseConnection frees the connection;
				// Unlist removes the player from the player list of the others).
				_ = inc.p.handle.Close()
				inc.c.Disconnect(text.Literal("join failed"))
				inc.c.CloseConnection()
				srv.players.roster.Unlist(inc.c)
				continue
			}
			if ret {
				return
			}
		}
	}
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

// emitJoin dispatches a player.JoinEvent to the server and world event buses if
// any listeners are registered.
func (srv *Server) emitJoin(tx *world.Tx, p *player.Player) {
	hasSrv := event.HasListeners[player.JoinEvent](&srv.events)
	hasWorld := tx != nil && !tx.Closed() && event.HasListeners[player.JoinEvent](tx.Events())
	if !hasSrv && !hasWorld {
		return
	}
	ev := player.JoinEvent{Player: p, Tx: tx}
	if hasSrv {
		event.Emit(&srv.events, &ev)
	}
	if hasWorld {
		event.Emit(tx.Events(), &ev)
	}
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

// MaxPlayerCount returns the maximum amount of players that are allowed to
// play on the server at the same time. Players trying to join when the server
// is full will be refused to enter. If the config has a maximum player count
// set to 0, MaxPlayerCount will return Server.PlayerCount + 1.
func (srv *Server) MaxPlayerCount() int {
	if srv.conf.MaxPlayers == 0 {
		return srv.players.count() + 1
	}
	return srv.conf.MaxPlayers
}

// PlayerCount returns the total number of players connected to the Server.
func (srv *Server) PlayerCount() int {
	return srv.players.count()
}

// WhitelistEnabled reports if the whitelist is currently enforced on the server.
func (srv *Server) WhitelistEnabled() bool {
	if srv.whitelist == nil {
		return false
	}
	return srv.whitelist.Enabled()
}

// WhitelistSetEnabled updates whether the whitelist is enforced. Turned
// on with [Whitelist] Enforce, it kicks the players online it does not
// hold who are not operators.
func (srv *Server) WhitelistSetEnabled(enabled bool) error {
	if srv.whitelist == nil {
		return ErrWhitelistUnavailable
	}
	srv.whitelist.SetEnabled(enabled)
	srv.enforceWhitelist()
	return nil
}

// WhitelistReload refreshes the whitelist contents from disk. With
// [Whitelist] Enforce, it then kicks the players online it no longer holds
// who are not operators.
func (srv *Server) WhitelistReload() error {
	if srv.whitelist == nil {
		return ErrWhitelistUnavailable
	}
	if err := srv.whitelist.Reload(); err != nil {
		return err
	}
	srv.enforceWhitelist()
	return nil
}

// enforceWhitelist kicks the players online the whitelist does not hold
// who are not operators, with its message, if it is on and enforced, as
// Java's enforce-whitelist does. Each is kicked on its owner, from a
// goroutine of its own.
func (srv *Server) enforceWhitelist() {
	if !srv.whitelist.Enforced() {
		return
	}
	msg := srv.whitelist.kickMessage()
	for _, p := range srv.players.snapshot() {
		if srv.operatorOf(p.id) || srv.whitelisted(p.id) {
			continue
		}
		go func(h *world.EntityHandle) {
			defer srv.recoverGoroutine("enforceWhitelist")
			player.Do(h, func(_ *world.Tx, p *player.Player) { p.Disconnect(msg) })
		}(p.handle)
	}
}

// whitelisted reports whether the whitelist holds the player of the
// identity passed: by its account on a server keyed by XUID, by its name
// otherwise.
func (srv *Server) whitelisted(id client.Identity) bool {
	if srv.IdentityKey() == identity.XUID {
		k, ok := accountKey(id)
		if !ok {
			return false
		}
		_, allowed := srv.whitelist.allowAccount(k)
		return allowed
	}
	_, allowed := srv.whitelist.Allow(nil, id, client.Profile{})
	return allowed
}

// WhitelistAdd adds a player to the whitelist: by name on a server keyed
// by name; on one keyed by XUID, the account of "xuid:<XUID>" or of the
// player online with the name, or else the name, held until an account
// joins with it.
func (srv *Server) WhitelistAdd(name string) (bool, error) {
	if srv.whitelist == nil {
		return false, ErrWhitelistUnavailable
	}
	en, _, err := srv.addition(name)
	if errors.Is(err, identity.ErrEmptyName) {
		return false, ErrWhitelistInvalidName
	} else if err != nil {
		return false, err
	}
	return srv.whitelist.add(en)
}

// WhitelistRemove removes a player from the whitelist, named as
// WhitelistAdd names it, or by the name the account of an entry last had.
func (srv *Server) WhitelistRemove(name string) (bool, error) {
	if srv.whitelist == nil {
		return false, ErrWhitelistUnavailable
	}
	k, err := srv.removal(Whitelisted, name)
	if errors.Is(err, identity.ErrEmptyName) {
		return false, ErrWhitelistInvalidName
	} else if err != nil {
		return false, err
	}
	return srv.whitelist.remove(k)
}

// WhitelistEntries returns the list of names currently present in the whitelist.
func (srv *Server) WhitelistEntries() ([]string, error) {
	if srv.whitelist == nil {
		return nil, ErrWhitelistUnavailable
	}
	return srv.entryStrings(srv.whitelist.view), nil
}

// OnlinePlayer is a player online, as the server knows it without asking its
// world: the identity its client logged in as and its handle.
type OnlinePlayer struct {
	// Name, XUID and UUID are those the client of the player logged in
	// with. Name is what Player.Name returns.
	Name, XUID string
	UUID       uuid.UUID
	// Handle is the handle of the player's entity: use player.Do with it to
	// act on the player in its world.
	Handle *world.EntityHandle
	// Addr is the address the client logged in from, nil if unknown: for a
	// proxied client, the address its proxy signed.
	Addr net.Addr
}

// Online returns the players online now, in the order they joined. It reads
// the server's list only and never waits for a world: call it from anywhere,
// including from inside a transaction, to name or count the players of every
// world.
func (srv *Server) Online() []OnlinePlayer {
	ps := srv.players.snapshot()
	out := make([]OnlinePlayer, len(ps))
	for i, p := range ps {
		out[i] = OnlinePlayer{Name: p.id.Name, XUID: p.id.XUID, UUID: p.id.UUID, Handle: p.handle, Addr: p.addr}
	}
	return out
}

// Players returns an iterator over the players online, in the order they
// joined.
//
// With a transaction, it yields the players of tx's world only, at once and
// in tx: the players of other worlds are not reachable from a transaction
// without waiting for their owners, which may be waiting for this one. Use
// Online for the names and the count of every player, and player.Do with
// their handles to act on them. The first time Players skips a player of
// another world, the server logs a warning naming the caller.
//
// Without one (tx == nil), from off any world owner, it yields every player,
// each in a transaction of its own world, one after another: each loop body
// runs on the yielded player's world owner, so blocking stalls that world, and
// world.Call, world.CallEntity, world.CallRef, and Task.Wait fail there with
// world.ErrOwnerWait. Called with nil from a world owner, it cannot wait for
// the owners of the players and yields nothing.
//
// Players returned are only valid within the block of the for loop used to
// iterate over them:
//
//	for p := range srv.Players(nil) {
//	  // p is valid here
//	  go func() {
//	    // p is no longer valid here
//	  }()
//	}
//	// p is no longer valid here
//
// Collecting all values from the iterator using a function such as
// slices.Collect immediately invalidates the players because their transactions
// will be finished. Use Player.H(), player.NewRef, or player.Do when a
// player must be referenced after the iterator callback returns.
func (srv *Server) Players(tx *world.Tx) iter.Seq[*player.Player] {
	if tx == nil {
		return srv.everyPlayer
	}
	handles := srv.players.handles()
	return func(yield func(*player.Player) bool) {
		for _, handle := range handles {
			e, ok := handle.Entity(tx)
			if !ok {
				srv.warnPlayersSkipped()
				continue
			}
			if !yield(e.(*player.Player)) {
				return
			}
		}
	}
}

// everyPlayer yields every player online, each in a transaction of its own
// world: Players(nil). It waits for the owners of their worlds, one after
// another, and so must not run inside a transaction.
func (srv *Server) everyPlayer(yield func(*player.Player) bool) {
	for _, handle := range srv.players.handles() {
		ret, err := player.Call(context.Background(), handle, func(_ *world.Tx, p *player.Player) (bool, error) {
			return !yield(p), nil
		})
		if err != nil {
			continue
		}
		if ret {
			return
		}
	}
}

// warnPlayersSkipped logs, the first time only, that Players(tx) skipped a
// player of another world than that of tx, naming the code that ranged over
// it: code that relied on Players reaching every world.
func (srv *Server) warnPlayersSkipped() {
	if !srv.playersSkipped.CompareAndSwap(false, true) {
		return
	}
	caller := "unknown"
	// 0 is this function, 1 the iterator of Players and 2 the function
	// ranging over it.
	if pc, file, line, ok := runtime.Caller(2); ok {
		caller = fmt.Sprintf("%s (%s:%d)", runtime.FuncForPC(pc).Name(), file, line)
	}
	srv.conf.Log.Warn("Server.Players(tx) yields the players of the world of tx only: use Server.Online for every player.", "caller", caller)
}

// Player looks for a player on the server with the UUID passed. If found, the
// entity handle is returned and the bool returns holds a true value. If not,
// the bool returned is false and the handle is nil.
func (srv *Server) Player(uuid uuid.UUID) (*world.EntityHandle, bool) {
	return srv.players.handle(uuid)
}

// PlayerByName looks for a player on the server with the name passed, in
// any case and with spaces around, as /kick finds one. If found, the entity
// handle is returned and the bool returned holds a true value. If not, the
// bool is false and the handle is nil
func (srv *Server) PlayerByName(name string) (*world.EntityHandle, bool) {
	if p, ok := srv.players.named(name); ok {
		return p.handle, true
	}
	return nil, false
}

// PlayerByXUID looks for a player on the server with the XUID passed. If
// found, the entity handle is returned and the bool returned is true. If no
// player with the XUID was found, nil and false are returned. On a server
// with Xbox Live sign-in off, the XUID of a player is what its client
// claimed (see Player.XUID): two players may claim one, and the first
// found is returned.
func (srv *Server) PlayerByXUID(xuid string) (*world.EntityHandle, bool) {
	return srv.players.byXUID(xuid)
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

// Close closes the server, making any call to Run/Accept cancel immediately.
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
	close(srv.initDone())
}

// initDone lazily initializes the done channel closed at the end of close.
func (srv *Server) initDone() chan struct{} {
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

// startListening starts making the EncodeBlock listener listen, accepting new
// connections from players.
func (srv *Server) startListening() {
	srv.wg.Add(len(srv.listeners))
	for i, l := range srv.listeners {
		srv.listening[i].Store(true)
		go srv.listen(i, l)
	}
}

// wait awaits the closing of all Listeners and Server.close finishing before
// logging closure and closing the incoming players channel.
func (srv *Server) wait() {
	defer close(srv.incoming)
	defer srv.recoverGoroutine("wait")
	srv.wg.Wait()
	<-srv.initDone()
	srv.conf.Log.Info("Server closed.", "uptime", time.Since(*srv.started.Load()).String())
}

func (srv *Server) allowPreLogin(j client.Join, login client.Login) bool {
	if !event.HasListeners[player.PreLoginEvent](&srv.events) {
		return true
	}
	ev := player.PreLoginEvent{
		Name: login.Identity.Name,
		UUID: login.Identity.UUID,
		XUID: login.Identity.XUID,
		Addr: login.Addr,
	}
	if event.Emit(&srv.events, &ev) {
		return true
	}
	reason := ev.Reason
	if reason == "" {
		reason = "Disconnected by server."
	}
	j.Reject(text.Literal(reason))
	return false
}

// join answers the Join of a client: it holds the join to the reconnect
// policy, loads the player, starts the game of the client and queues the
// player for Accept.
func (srv *Server) join(ctx context.Context, j client.Join) {
	login := j.Login()
	if !srv.allowPreLogin(j, login) {
		return
	}
	if srv.IdentityKey() == identity.XUID {
		// The Allower of the lists refuses such a login too: a listener
		// that lets one in without it never lets a self-named XUID match an
		// entry.
		k, ok := accountKey(login.Identity)
		if !ok {
			j.Reject(text.Literal(errNoAccount))
			srv.conf.Log.Debug("spawn failed: no Xbox Live account vouched for", "raddr", login.Addr)
			return
		}
		previous := ""
		if srv.known != nil {
			previous = srv.known.seenKey(k, login.Identity.Name, login.Identity.UUID)
		}
		srv.followRename(k, login.Identity.Name, previous)
	}
	// A player still online leaves before the joining one is loaded: the
	// server then loads what it saved of the player as it left.
	if handle, ok := srv.online(login.Identity); ok {
		if !srv.handleReconnect(j, login, handle) {
			return
		}
	} else if srv.IdentityKey() == identity.XUID {
		if other, ok := srv.players.named(login.Identity.Name); ok && other.id.UUID != login.Identity.UUID {
			j.Reject(text.Literal("A player with that name is already online."))
			srv.conf.Log.Debug("spawn failed: another account with that name is online", "name", login.Identity.Name, "raddr", login.Addr)
			return
		}
	}

	var (
		fallback  bool
		requested world.Dimension
	)
	d, w, moved, err := srv.loadPlayer(login.Identity, func(dim world.Dimension) *world.World {
		requested = dim
		dest := srv.dimension(dim)
		if dest == nil {
			return srv.world
		}
		if dest.Dimension() != dim {
			fallback = true
		}
		return dest
	})
	if err != nil {
		// A record refused, such as one of another name, chose no world.
		fallback = false
	}
	if moved {
		srv.moveSpawn(login.Identity)
	}
	if err != nil || fallback {
		w = srv.world
		// The chunks of the spawn of a first join load while the world
		// ticks on. The search ends early only if the client left or the
		// world closes: the join ends then, rather than spawn the player
		// where its record left it, or at the origin.
		pos, err := w.FindPlayerSpawn(ctx, w.Spawn())
		if err != nil {
			j.Reject(text.Literal("Connection timeout."))
			srv.conf.Log.Debug("spawn search failed: "+err.Error(), "raddr", login.Addr)
			return
		}
		d.Position = pos
		if fallback {
			d.Velocity = mgl64.Vec3{}
			srv.conf.Log.Info("Relocating player from disabled dimension.", "requested", fmt.Sprint(requested), "target", fmt.Sprint(w.Dimension()))
		} else {
			d.GameMode = w.DefaultGameMode()
		}
	}

	start, cancel := ctx, context.CancelFunc(func() {})
	if srv.conf.SpawnTimeout > 0 {
		start, cancel = context.WithTimeout(ctx, srv.conf.SpawnTimeout)
	}
	c, err := j.Start(start, srv.game(login, d, w))
	timedOut := errors.Is(start.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	cancel()
	if err != nil {
		if timedOut {
			// The client never told it spawned: it holds the slot of a
			// player and its session no longer.
			j.Reject(text.Literal(srv.conf.SpawnTimeoutMessage))
			srv.conf.Log.Debug("spawn failed: timed out", "raddr", login.Addr, "timeout", srv.conf.SpawnTimeout.String())
			return
		}
		j.Reject(text.Literal("Connection timeout."))

		srv.conf.Log.Debug("spawn failed: "+err.Error(), "raddr", login.Addr)
		return
	}
	srv.queueJoin(j, login, c, d, w)
}

func (srv *Server) queueJoin(j client.Join, login client.Login, c client.Joining, d player.Config, w *world.World) {
	if srv.closing.Load() {
		c.Disconnect(srv.conf.ShutdownMessage.F().Text(login.Locale))
		c.CloseConnection()
		srv.players.roster.Unlist(c)
		return
	}
	inc := srv.createPlayer(login, c, d, w)
	select {
	case srv.incoming <- inc:
	case <-srv.idleStop:
		srv.pwg.Done()
		_ = inc.p.handle.Close()
		c.Disconnect(srv.conf.ShutdownMessage.F().Text(login.Locale))
		c.CloseConnection()
		srv.players.roster.Unlist(c)
	}
}

// welcome welcomes the player p, which just spawned: it subscribes p to the
// chat and writes the join message of the server, unless it has none, with
// the name of p.
func (srv *Server) welcome(p *player.Player) {
	ch := srv.Chat()
	ch.Subscribe(p)
	if !srv.conf.JoinMessage.Zero() {
		ch.Writet(srv.conf.JoinMessage, p.Name())
	}
}

// game returns the Game a client of login starts in, as the player d in w.
func (srv *Server) game(login client.Login, d player.Config, w *world.World) client.Game {
	return client.Game{
		Name:           srv.conf.Name,
		Level:          srv.world,
		World:          w,
		Position:       d.Position,
		Rotation:       d.Rotation,
		Permissions:    srv.permissionsOf(login.Identity),
		MaxChunkRadius: srv.conf.MaxChunkRadius,
		PermissionsOf:  srv.PlayerPermissions,
		RequestRole:    srv.requestRole,
		Roster:         &srv.players.roster,
	}
}

// handleReconnect holds the join of a client that logged in as a player
// still online, handle, to the reconnect policy of the server: by its UUID,
// by its name on a server keyed by name, by its account on one keyed by
// XUID. It reports whether the client may join.
func (srv *Server) handleReconnect(j client.Join, login client.Login, handle *world.EntityHandle) bool {
	id := handle.UUID()
	switch srv.conf.ReconnectPolicy {
	case ReconnectKickExisting:
		player.Do(handle, func(_ *world.Tx, p *player.Player) {
			p.Disconnect("Logged in from another location.")
		})
		if srv.waitForPlayerRemoval(id, 5*time.Second) {
			return true
		}
		j.Reject(text.Literal("Already logged in."))
		srv.conf.Log.Debug("spawn failed: already logged in", "raddr", login.Addr)
		return false
	default:
		j.Reject(text.Literal("Already logged in."))
		srv.conf.Log.Debug("spawn failed: already logged in", "raddr", login.Addr)
		return false
	}
}

func (srv *Server) waitForPlayerRemoval(id uuid.UUID, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer timer.Stop()
	defer ticker.Stop()

	for {
		if _, ok := srv.Player(id); !ok {
			return true
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			return false
		}
	}
}

// dimension returns a world by a dimension passed.
func (srv *Server) dimension(dimension world.Dimension) *world.World {
	if w := srv.dimensions[dimension]; w != nil {
		return w
	}
	return srv.world
}

// left handles the player c leaving with its client: the server saves it
// and stops counting it online. It is the Left hook of every player the
// server makes.
func (srv *Server) left(tx *world.Tx, c *player.Player) {
	// Always decrement the wait group because createPlayer unconditionally increments it.
	defer srv.pwg.Done()
	srv.stats.leaves.Inc()

	online, ok := srv.players.player(c.UUID())
	if !ok {
		// When a player disconnects immediately after a session is started, it
		// might not be added to the players map yet. This is expected, but we
		// need to be careful not to crash when this happens.
		return
	}
	// The player stays online until it is saved: a client logging in as it
	// waits for it to go before the server loads what it saved.
	defer srv.players.remove(c.UUID())
	if event.HasListeners[player.QuitEvent](&srv.events) {
		ev := player.QuitEvent{Player: c, Tx: tx}
		event.Emit(&srv.events, &ev)
	}

	if tx != nil {
		// The snapshot holds inventories of its own: the player's are
		// closed as it is torn down, while the provider may keep the data.
		// It is newer than any a checkpoint captured and may still write.
		p := capturedPlayer{key: srv.dataKey(online.id), seq: srv.playerSaves.next(), data: c.Snapshot()}
		if _, err := srv.playerSaves.save(srv.conf.PlayerProvider, p, tx.World()); err != nil {
			srv.conf.Log.Error("Save player data: " + err.Error())
		}
	} else {
		srv.conf.Log.Error("Save player data: player's worlds closed before teardown; data not saved", "uuid", c.UUID())
	}
}

// createPlayer creates a new player instance, the player of the client c
// that logged in as login says, and binds c to it.
func (srv *Server) createPlayer(login client.Login, c client.Joining, conf player.Config, w *world.World) incoming {
	srv.pwg.Add(1)
	srv.stats.joins.Inc()

	id := login.Identity
	conf.Name = id.Name
	conf.XUID = id.XUID
	conf.UUID = id.UUID
	conf.DataUUID = srv.dataKey(id)
	conf.Locale = login.Locale
	conf.Skin = login.Skin
	conf.Client = c
	conf.Left = srv.left
	conf.QuitMessage = srv.conf.QuitMessage
	conf.Chat = srv.Chat()
	conf.AntiCheat, conf.AntiCheatExempt = srv.conf.AntiCheat, srv.conf.AntiCheatExempt
	conf.Permissions = func(*player.Player) client.Permissions { return srv.permissionsOf(id) }
	conf.Log = srv.conf.Log.With("name", id.Name, "uuid", id.UUID.String(), "data-uuid", conf.DataUUID.String(), "raddr", addrString(login.Addr))

	handle := world.EntitySpawnOpts{Position: conf.Position, ID: id.UUID}.New(player.Type, conf)
	c.Bind(handle, conf.Skin)
	return incoming{c: c, w: w, conf: conf, p: &onlinePlayer{id: id, handle: handle, addr: login.Addr}}
}

// addrString returns the address passed as a string, "" if it is nil.
func addrString(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	return addr.String()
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

func (srv *Server) registerWorld(dim world.Dimension, w *world.World) {
	if w == nil {
		return
	}
	srv.dimensions[dim] = w
	cmd.SetWorlds(serverWorlds{srv: srv})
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
