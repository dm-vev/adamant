package server

import (
	"errors"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
)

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
	if err := srv.whitelist.reloadKeepingEntries(); err != nil {
		return err
	}
	srv.enforceWhitelist()
	return nil
}

// reloadKeepingEntries preserves the active list if reloadLocked finds a
// missing file, resets the list and then cannot create the replacement.
func (w *Whitelist) reloadKeepingEntries() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	before := w.players
	if err := w.reloadLocked(); err != nil {
		w.players = before
		return err
	}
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
