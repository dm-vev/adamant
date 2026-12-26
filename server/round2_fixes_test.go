package server

import (
	"archive/zip"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/identity"
)

func TestExpiredBanFallsThroughToActiveIPOrCIDRBan(t *testing.T) {
	now := time.Unix(10000, 0)
	bans, err := loadBans(filepath.Join(t.TempDir(), "bans.json"))
	if err != nil {
		t.Fatal(err)
	}
	bans.now = func() time.Time { return now }
	past := now.Add(-time.Minute)

	aliceKey, _ := identity.OfXUID(steveXUID)
	if _, err := bans.add(entry{key: aliceKey, name: "Alice", ban: banFields{expires: past}}, "old player ban"); err != nil {
		t.Fatal(err)
	}
	if _, err := bans.addAddress("192.0.2.8", "old exact ip ban", banFields{expires: past}); err != nil {
		t.Fatal(err)
	}
	if _, err := bans.addAddress("192.0.2.0/24", "active cidr ban", banFields{}); err != nil {
		t.Fatal(err)
	}

	hit, ok := bans.bannedAccount("192.0.2.8", aliceKey)
	if !ok || !hit.ip || hit.reason != "active cidr ban" {
		t.Fatalf("bannedAccount = (%+v, %t), want active cidr ban", hit, ok)
	}

	// Re-add expired entries and verify name-keyed banned() also falls through.
	if _, err := bans.add(entry{key: aliceKey, name: "Alice", ban: banFields{expires: past}}, "old player ban"); err != nil {
		t.Fatal(err)
	}
	if _, err := bans.addAddress("192.0.2.8", "old exact ip ban", banFields{expires: past}); err != nil {
		t.Fatal(err)
	}
	hit, ok = bans.banned("192.0.2.8", "Alice")
	if !ok || !hit.ip || hit.reason != "active cidr ban" {
		t.Fatalf("banned = (%+v, %t), want active cidr ban", hit, ok)
	}

	// Verify expired entries were pruned even though an active hit was returned.
	if got := bans.entries(false); len(got) != 0 {
		t.Fatalf("expired player ban was not pruned: %v", got)
	}
	if got := bans.entries(true); len(got) != 1 || got[0] != "192.0.2.0/24" {
		t.Fatalf("ip bans after prune = %v, want [192.0.2.0/24]", got)
	}
}

func TestAllowAccountRejectsBannedAttackerBeforeBindingPending(t *testing.T) {
	dir := t.TempDir()
	srv, _ := xuidConfig(t, filepath.Join(dir, "white-list.txt"), true)
	if _, err := srv.Op("Alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.WhitelistAdd("Alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.SetRole("Alice", client.RoleMember, 0); err != nil {
		t.Fatal(err)
	}
	attackerXUID := "2535412345678999"
	if _, err := srv.BanPlayer("xuid:"+attackerXUID, "banned attacker"); err != nil {
		t.Fatal(err)
	}

	attacker := account("Alice", attackerXUID)
	if msg, ok := srv.conf.Allower.Allow(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 10), Port: 19132}, attacker, client.Profile{}); ok || msg == "" {
		t.Fatalf("banned attacker was allowed: ok=%t msg=%q", ok, msg)
	}
	if srv.operatorOf(attacker) {
		t.Fatal("banned attacker stole Alice's pending op")
	}
	if _, ok := srv.roleEntry(attacker); ok {
		t.Fatal("banned attacker stole Alice's pending role")
	}

	// Legitimate Alice can still claim her pending entries.
	alice := account("Alice", steveXUID)
	if msg, ok := srv.conf.Allower.Allow(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 11), Port: 19132}, alice, client.Profile{}); !ok {
		t.Fatalf("legitimate Alice was refused: %q", msg)
	}
	if !srv.operatorOf(alice) {
		t.Fatal("legitimate Alice did not receive her pending op")
	}
}

func TestFollowRenameUpdatesRoles(t *testing.T) {
	dir := t.TempDir()
	srv, _ := xuidConfig(t, filepath.Join(dir, "white-list.txt"), true)
	if _, err := srv.SetRole("Steve", client.RoleVisitor, 0); err != nil {
		t.Fatal(err)
	}
	k, _ := identity.OfXUID(steveXUID)
	if _, _, err := srv.roles.bind(k, "Steve"); err != nil {
		t.Fatal(err)
	}
	srv.followRename(k, "Stephen", "Steve")
	en, ok := srv.roles.entry(k)
	if !ok || en.name != "Stephen" {
		t.Fatalf("role entry after rename = (%+v, %t), want name Stephen", en, ok)
	}
}

func TestUnzipWorldRejectsWindowsBackslashZipSlip(t *testing.T) {
	dir := t.TempDir()
	for _, bad := range []string{`..\evil.txt`, `sub\..\..\evil.txt`, `\abs.txt`} {
		archive := filepath.Join(dir, "bad.zip")
		f, err := os.Create(archive)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		w, err := zw.Create(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("pwned")); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dir, "out")
		if err := os.MkdirAll(dest, 0755); err != nil {
			t.Fatal(err)
		}
		if err := unzipWorld(archive, dest); err == nil {
			t.Errorf("unzipWorld accepted malicious entry %q", bad)
		}
	}
}
