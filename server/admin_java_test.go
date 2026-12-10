package server

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/identity"
	"github.com/dm-vev/adamant/server/player"
	"github.com/google/uuid"
)

func javaAccount(name string, id uuid.UUID) client.Identity {
	return client.Identity{Name: name, UUID: id, Authenticated: true}
}

func TestAccountKeyJavaUUID(t *testing.T) {
	id := uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5")

	k, ok := accountKey(javaAccount("Notch", id))
	if !ok {
		t.Fatal("accountKey rejected authenticated Java identity")
	}
	if got, ok := k.JavaUUID(); !ok || got != id || k.String() != "java:"+id.String() {
		t.Fatalf("accountKey = %v (%v, %t), want java:%s", k, got, ok, id)
	}

	// XUID takes precedence when both XUID and UUID are present.
	both := client.Identity{Name: "Bedrock", UUID: id, XUID: steveXUID, Authenticated: true}
	kBoth, ok := accountKey(both)
	if !ok {
		t.Fatal("accountKey rejected Bedrock identity with XUID and UUID")
	}
	if x, ok := kBoth.XUID(); !ok || x != steveXUID {
		t.Fatalf("accountKey with XUID+UUID = %v, want xuid:%s", kBoth, steveXUID)
	}

	if _, ok := accountKey(client.Identity{Name: "Offline", UUID: id, Authenticated: false}); ok {
		t.Error("accountKey accepted unauthenticated Java identity")
	}
	if _, ok := accountKey(client.Identity{Name: "NoID", Authenticated: true}); ok {
		t.Error("accountKey accepted authenticated identity with nil UUID and empty XUID")
	}
}

func TestAdminListsJavaUUID(t *testing.T) {
	javaID1 := uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5")
	javaID2 := uuid.MustParse("853c80ef-3c37-49fd-aa49-938b674adae6")
	javaKey1 := "java:" + javaID1.String()
	javaKey2 := "java:" + javaID2.String()

	for _, wlName := range []string{"white-list.txt", "white-list.toml"} {
		t.Run(wlName, func(t *testing.T) {
			dir := t.TempDir()
			wlPath := filepath.Join(dir, wlName)
			srv, _ := xuidConfig(t, wlPath, true)

			// Whitelist by java:<uuid> and by pending name.
			if added, err := srv.WhitelistAdd(javaKey1); !added || err != nil {
				t.Fatalf("WhitelistAdd(%s) = %t, %v", javaKey1, added, err)
			}
			if added, err := srv.WhitelistAdd("PendingJava"); !added || err != nil {
				t.Fatalf("WhitelistAdd(PendingJava) = %t, %v", added, err)
			}
			if _, ok := srv.conf.Allower.Allow(nil, javaAccount("Notch", javaID1), client.Profile{}); !ok {
				t.Fatal("whitelisted Java player refused")
			}
			if _, ok := srv.conf.Allower.Allow(nil, javaAccount("Stranger", uuid.New()), client.Profile{}); ok {
				t.Fatal("stranger Java player allowed through whitelist")
			}
			// Pending name binds to the first authenticated Java player with that name.
			if _, ok := srv.conf.Allower.Allow(nil, javaAccount("PendingJava", javaID2), client.Profile{}); !ok {
				t.Fatal("pending Java name refused")
			}
			if _, ok := srv.conf.Allower.Allow(nil, javaAccount("PendingJava", uuid.New()), client.Profile{}); ok {
				t.Fatal("second account claiming bound PendingJava name was allowed")
			}

			// Reload whitelist and verify java:<uuid> entries persist cleanly.
			reloadedWL, err := LoadWhitelist(wlPath)
			if err != nil {
				t.Fatalf("LoadWhitelist: %v", err)
			}
			k1, _ := identity.OfJavaUUID(javaID1)
			k2, _ := identity.OfJavaUUID(javaID2)
			if _, ok := reloadedWL.allowAccount(k1); !ok {
				t.Error("reloaded whitelist lost javaKey1")
			}
			if _, ok := reloadedWL.allowAccount(k2); !ok {
				t.Error("reloaded whitelist lost bound javaKey2")
			}
			if removed, err := srv.WhitelistRemove(javaKey1); !removed || err != nil {
				t.Fatalf("WhitelistRemove(%s) = %t, %v", javaKey1, removed, err)
			}

			// Op / Deop by java:<uuid> and reload ops.json.
			if added, err := srv.Op(javaKey1); !added || err != nil {
				t.Fatalf("Op(%s) = %t, %v", javaKey1, added, err)
			}
			if !srv.operatorOf(javaAccount("RenamedNotch", javaID1)) {
				t.Error("Java operator not recognized after rename")
			}
			if _, ok := srv.conf.Allower.Allow(nil, javaAccount("RenamedNotch", javaID1), client.Profile{}); !ok {
				t.Error("Java operator off whitelist was refused")
			}
			reloadedOps, err := loadOperators(filepath.Join(dir, "ops.json"))
			if err != nil {
				t.Fatalf("loadOperators: %v", err)
			}
			if !reloadedOps.hasKey(k1) {
				t.Error("ops.json lost Java operator on reload")
			}

			// Role by java:<uuid> and reload permissions.json.
			if changed, err := srv.SetRole(javaKey2, client.RoleVisitor, 0); !changed || err != nil {
				t.Fatalf("SetRole(%s) = %t, %v", javaKey2, changed, err)
			}
			reloadedRoles, _, err := loadRoles(filepath.Join(dir, "permissions.json"))
			if err != nil {
				t.Fatalf("loadRoles: %v", err)
			}
			if _, ok := reloadedRoles.entry(k2); !ok {
				t.Error("permissions.json lost Java role on reload")
			}

			// Ban / Pardon by java:<uuid> overrides operator and whitelist.
			if added, err := srv.BanPlayer(javaKey1, "griefing"); !added || err != nil {
				t.Fatalf("BanPlayer(%s) = %t, %v", javaKey1, added, err)
			}
			if msg, ok := srv.conf.Allower.Allow(nil, javaAccount("RenamedNotch", javaID1), client.Profile{}); ok || !strings.Contains(msg, "griefing") {
				t.Fatalf("banned Java player Allow = %t %q", ok, msg)
			}
			reloadedBans, err := loadBans(filepath.Join(dir, "banned-players.json"))
			if err != nil {
				t.Fatalf("loadBans: %v", err)
			}
			if _, ok := reloadedBans.bannedAccount("", k1); !ok {
				t.Error("banned-players.json lost Java ban on reload")
			}
			if pardoned, err := srv.PardonPlayer(javaKey1); !pardoned || err != nil {
				t.Fatalf("PardonPlayer(%s) = %t, %v", javaKey1, pardoned, err)
			}
			if _, ok := srv.conf.Allower.Allow(nil, javaAccount("RenamedNotch", javaID1), client.Profile{}); !ok {
				t.Fatal("pardoned Java operator still refused")
			}
			if removed, err := srv.Deop(javaKey1); !removed || err != nil {
				t.Fatalf("Deop(%s) = %t, %v", javaKey1, removed, err)
			}
		})
	}
}

func TestJavaJoinKnownPlayersAndBan(t *testing.T) {
	dir := t.TempDir()
	knownPath := filepath.Join(dir, "known-players.json")
	jt := newJoinTest(t, player.NopProvider{}, Config{IdentityKey: identity.XUID})
	var err error
	if jt.srv.known, _, err = loadKnownPlayers(knownPath, nil); err != nil {
		t.Fatal(err)
	}
	jt.start()

	javaID := uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5")
	j := joinLogin("JavaPlayer", "")
	j.L.Identity = javaAccount("JavaPlayer", javaID)
	jt.join(t, j)

	k, _ := identity.OfJavaUUID(javaID)
	if p, ok := jt.srv.known.named("javaplayer"); !ok || p.key() != k || p.UUID != javaID {
		t.Fatalf("known.named(javaplayer) = %+v, %t", p, ok)
	}
	if _, ok := jt.srv.PlayerByName("JavaPlayer"); !ok {
		t.Fatal("PlayerByName did not find online Java player")
	}
	if h, ok := jt.srv.players.byAccount(k); !ok || h.UUID() != javaID {
		t.Fatalf("players.byAccount(%s) = %v, %t", k, h, ok)
	}

	if err := jt.srv.Close(); err != nil {
		t.Fatal(err)
	}
	reloaded, existed, err := loadKnownPlayers(knownPath, nil)
	if err != nil || !existed {
		t.Fatalf("reload known-players.json: %t, %v", existed, err)
	}
	if p, ok := reloaded.accountKey(k); !ok || p.Name != "JavaPlayer" || p.XUID != "" {
		t.Fatalf("reloaded account = %+v, %t", p, ok)
	}
}

func TestCrossEditionSameNameRefusesSecondAccountOnlineAndDisambiguatesOffline(t *testing.T) {
	dir := t.TempDir()
	knownPath := filepath.Join(dir, "known-players.json")
	jt := newJoinTest(t, player.NopProvider{}, Config{IdentityKey: identity.XUID})
	var err error
	if jt.srv.known, _, err = loadKnownPlayers(knownPath, nil); err != nil {
		t.Fatal(err)
	}
	jt.start()
	defer func() { _ = jt.srv.Close() }()

	// Bedrock Steve (xuid) joins first.
	bJoin := joinLogin("Steve", steveXUID)
	bJoin.L.Identity.Authenticated = true
	jt.join(t, bJoin)

	// Java Steve (distinct java:<uuid>) joins simultaneously -> refused without kicking Bedrock Steve!
	javaID := uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5")
	jJoin := joinLogin("Steve", "")
	jJoin.L.Identity = javaAccount("Steve", javaID)
	jt.l.Send(jJoin)
	awaitRejected(t, jJoin, "A player with that name is already online.")
	if _, ok := jt.srv.Player(bJoin.L.Identity.UUID); !ok {
		t.Fatal("existing Bedrock player was wrongly kicked on Java same-name collision")
	}

	// Simulate both accounts having been seen offline with normalized name "Steve".
	bKey, _ := identity.OfXUID(steveXUID)
	jKey, _ := identity.OfJavaUUID(javaID)
	jt.srv.known.seenKey(jKey, "Steve", javaID)
	matches := jt.srv.known.namedAll("steve")
	if len(matches) != 2 {
		t.Fatalf("namedAll(steve) = %d entries, want 2 (xuid + java)", len(matches))
	}

	// When Bedrock Steve disconnects, ResolvePlayer("Steve") must report ambiguity instead of silently picking one!
	if bHandle, ok := jt.srv.Player(bJoin.L.Identity.UUID); ok {
		if pl, ok := jt.srv.players.player(bJoin.L.Identity.UUID); ok {
			_ = pl
		}
		_ = bHandle
	}
	// Disconnect Bedrock Steve via direct registry removal for offline disambiguation test.
	jt.srv.players.mu.Lock()
	delete(jt.srv.players.online, bJoin.L.Identity.UUID)
	jt.srv.players.mu.Unlock()

	if _, err := jt.srv.ResolvePlayer("Steve"); err == nil || !strings.Contains(err.Error(), "several known accounts") ||
		!strings.Contains(err.Error(), bKey.String()) || !strings.Contains(err.Error(), jKey.String()) {
		t.Fatalf("ResolvePlayer(Steve) = %v, want disambiguation listing %s and %s", err, bKey, jKey)
	}
}
