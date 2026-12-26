package server

import (
	"net"
	"path/filepath"
	"testing"

	"github.com/dm-vev/adamant/server/client"
)

func TestAllowAccountDoesNotBindRoleBeforeWhitelistCheck(t *testing.T) {
	dir := t.TempDir()
	srv, _ := xuidConfig(t, filepath.Join(dir, "white-list.txt"), true)
	if _, err := srv.SetRole("Alice", client.RoleMember, 0); err != nil {
		t.Fatal(err)
	}

	attacker := account("Alice", "2535412345678998")
	if msg, ok := srv.conf.Allower.Allow(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 20), Port: 19132}, attacker, client.Profile{}); ok || msg == "" {
		t.Fatalf("unwhitelisted attacker was allowed: ok=%t msg=%q", ok, msg)
	}
	if _, ok := srv.roleEntry(attacker); ok {
		t.Fatal("unwhitelisted attacker stole Alice's pending role")
	}

	// Whitelist Alice; now admitting her should bind the pending role.
	if _, err := srv.WhitelistAdd("Alice"); err != nil {
		t.Fatal(err)
	}
	alice := account("Alice", steveXUID)
	if msg, ok := srv.conf.Allower.Allow(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 21), Port: 19132}, alice, client.Profile{}); !ok {
		t.Fatalf("whitelisted Alice was refused: %q", msg)
	}
	if en, ok := srv.roleEntry(alice); !ok || en.role.role != client.RoleMember {
		t.Fatalf("whitelisted Alice role = (%+v, %t), want member", en, ok)
	}
}
