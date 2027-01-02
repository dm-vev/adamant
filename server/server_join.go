package server

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net"
	"time"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/event"
	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// incoming holds data of a player that is connecting to the server.
type incoming struct {
	conf player.Config
	c    client.Joining
	p    *onlinePlayer
	w    *world.World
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
		for inc := range srv.incoming {
			if !srv.players.tryAdd(inc.p, srv.IdentityKey() == identity.XUID) {
				srv.discardIncoming(inc, text.Literal("Already logged in."))
				continue
			}
			// Check after insertion so a concurrent shutdown either finds
			// the player in its snapshot or leaves cleanup to us.
			if srv.closing.Load() {
				srv.players.remove(inc.p.handle.UUID())
				srv.discardIncoming(inc, srv.conf.ShutdownMessage.F().Text(inc.conf.Locale))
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
				srv.discardIncoming(inc, text.Literal("join failed"))
				continue
			}
			if ret {
				return
			}
		}
	}
}

// discardIncoming tears down a client that never spawned, so its player's
// Left hook will not run. Close must wait until the client is unlisted.
func (srv *Server) discardIncoming(inc incoming, reason text.Text) {
	defer srv.pwg.Done()
	defer srv.players.roster.Unlist(inc.c)
	defer inc.c.CloseConnection()
	_ = inc.p.handle.Close()
	inc.c.Disconnect(reason)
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
	srv.queueJoin(login, c, d, w)
}

func (srv *Server) queueJoin(login client.Login, c client.Joining, d player.Config, w *world.World) {
	if srv.closing.Load() {
		c.Disconnect(srv.conf.ShutdownMessage.F().Text(login.Locale))
		c.CloseConnection()
		srv.players.roster.Unlist(c)
		return
	}
	inc := srv.createPlayer(login, c, d, w)
	// Bind may panic in a protocol adapter. The listener recovers the
	// panic, but the unspawned player still needs to be released.
	bound := false
	defer func() {
		if !bound {
			srv.discardIncoming(inc, text.Literal("join failed"))
		}
	}()
	c.Bind(inc.p.handle, inc.conf.Skin)
	bound = true
	select {
	case srv.incoming <- inc:
	case <-srv.idleStop:
		srv.discardIncoming(inc, srv.conf.ShutdownMessage.F().Text(login.Locale))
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
		case <-srv.idleStop:
			return false
		case <-timer.C:
			return false
		}
	}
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

// createPlayer creates the player of the client c that logged in as login says.
func (srv *Server) createPlayer(login client.Login, c client.Joining, conf player.Config, w *world.World) incoming {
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
	srv.pwg.Add(1)
	srv.stats.joins.Inc()
	return incoming{c: c, w: w, conf: conf, p: &onlinePlayer{id: id, handle: handle, addr: login.Addr}}
}

// addrString returns the address passed as a string, "" if it is nil.
func addrString(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	return addr.String()
}
