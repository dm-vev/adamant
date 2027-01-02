package server

import (
	"context"
	"fmt"
	"iter"
	"net"
	"runtime"

	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/google/uuid"
)

// tryAdd checks again because two joins can both pass the reconnect check
// before either reaches Accept. By now both have loaded player data, so
// only the first can safely spawn. Check and insert under the same lock.
func (r *players) tryAdd(p *onlinePlayer, byAccount bool) bool {
	id, name := p.handle.UUID(), normalizeName(p.id.Name)
	key, verified := accountKey(p.id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.online[id] != nil {
		return false
	}
	for _, other := range r.online {
		if name != "" && normalizeName(other.id.Name) == name {
			return false
		}
		// Compare account keys, as equivalent decimal XUIDs can differ
		// in their leading zeroes. A claimed XUID is never a key.
		if byAccount && verified {
			if otherKey, ok := accountKey(other.id); ok && key == otherKey {
				return false
			}
		}
	}
	if r.online == nil {
		r.online = make(map[uuid.UUID]*onlinePlayer)
	}
	r.joins++
	p.joined = r.joins
	r.online[id] = p
	return true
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
