package server

import (
	"sync"
	"testing"

	"github.com/dm-vev/adamant/server/player"
)

func TestOnlineConcurrentLookups(t *testing.T) {
	srv := &Server{}
	a, b := newOnlinePlayer("Alice", "1"), newOnlinePlayer("Bob", "2")
	defer a.handle.Close()
	defer b.handle.Close()
	srv.players.add(a)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 500 {
			srv.players.add(b)
			srv.players.remove(b.id.UUID)
		}
	})
	defer wg.Wait()
	for range 500 {
		ps := srv.Online()
		if len(ps) < 1 || len(ps) > 2 || ps[0].Name != "Alice" || ps[0].Handle != a.handle {
			t.Fatalf("lost first player in snapshot: %+v", ps)
		}
		if len(ps) == 2 && (ps[1].Handle != b.handle || ps[1].UUID != b.id.UUID || ps[1].XUID != "2") {
			t.Fatalf("inconsistent second player: %+v", ps[1])
		}
		ps[0].Name = "changed"
		if h, ok := srv.PlayerByName(" ALICE "); !ok || h != a.handle {
			t.Fatal("snapshot mutation or unrelated removal changed name lookup")
		}
		if h, ok := srv.Player(b.id.UUID); (ok && h != b.handle) || (!ok && h != nil) {
			t.Fatal("inconsistent UUID lookup")
		}
		if h, ok := srv.PlayerByXUID("2"); (ok && h != b.handle) || (!ok && h != nil) {
			t.Fatal("inconsistent XUID lookup")
		}
	}
}

func TestServerPlayersRemovalDuringIteration(t *testing.T) {
	jt := newJoinTest(t, player.NopProvider{}, Config{})
	jt.start()
	a := jt.join(t, joinLogin("Alice", "1"))
	b := jt.join(t, joinLogin("Bob", "2"))
	snap := jt.srv.Online()
	for p := range jt.srv.Players(nil) {
		p.Disconnect("Leaving")
		break
	}
	if len(snap) != 2 || snap[0].Handle != a || snap[1].Handle != b {
		t.Errorf("original snapshot changed after disconnect: %+v", snap)
	}
	if current := jt.srv.Online(); len(current) != 1 || current[0].Handle != b {
		t.Errorf("players after breaking out of iteration = %+v, want only Bob", current)
	}
	if h, ok := jt.srv.PlayerByName("Alice"); ok || h != nil {
		t.Error("disconnected player is still visible by name")
	}
}

func TestServerConcurrentAdmission(t *testing.T) {
	for _, tc := range []struct {
		name      string
		a, b      string
		byAccount bool
		want      int
	}{
		{"claimed XUID", "123", "123", false, 2},
		{"same account", "123", "123", true, 1},
		{"normalized account", "0123", "123", true, 1},
		{"different accounts", "123", "124", true, 2},
		{"Java UUIDs", "", "", true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r players
			a, b := newOnlinePlayer("Alice", tc.a), newOnlinePlayer("Bob", tc.b)
			defer a.handle.Close()
			defer b.handle.Close()
			a.id.Authenticated, b.id.Authenticated = tc.byAccount, tc.byAccount
			added := make(chan bool, 2)
			for _, p := range []*onlinePlayer{a, b} {
				go func() { added <- r.tryAdd(p, tc.byAccount) }()
			}
			var accepted int
			for range 2 {
				if <-added {
					accepted++
				}
			}
			if accepted != tc.want || r.count() != tc.want {
				t.Fatalf("accepted %d, online %d, want %d", accepted, r.count(), tc.want)
			}
		})
	}
}
