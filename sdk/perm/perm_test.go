package perm_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dm-vev/adamant/sdk/perm"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/player"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

func TestPermHierarchyWildcardsNegationAndPersistence(t *testing.T) {
	store := perm.New(nil)
	store.SetDefaultGroup("member")
	store.GrantGroup("member", "chat.send")
	store.GrantGroup("member", "shop.buy")

	store.Inherit("vip", "member")
	store.GrantGroup("vip", "shop.*")
	store.GrantGroup("vip", "-shop.admin")

	store.Inherit("admin", "vip")
	store.GrantGroup("admin", "*")

	alice := uuid.NewString()
	bob := uuid.NewString()
	store.AddGroup(alice, "vip")
	store.AddGroup(bob, "admin")
	store.Grant(bob, "-server.stop")

	if !store.Has(alice, "chat.send") {
		t.Fatal("alice should inherit chat.send from member")
	}
	if !store.Has(alice, "shop.sell") {
		t.Fatal("alice should match shop.* wildcard")
	}
	if store.Has(alice, "shop.admin") {
		t.Fatal("alice should be denied shop.admin via explicit negation")
	}
	if !store.Has(bob, "anything.at.all") {
		t.Fatal("bob should match * wildcard")
	}
	if store.Has(bob, "server.stop") {
		t.Fatal("bob should be denied server.stop via player-level negation")
	}

	if !slices.Equal(store.GroupsOf(alice), []string{"vip"}) {
		t.Fatalf("GroupsOf(alice) = %v", store.GroupsOf(alice))
	}

	path := filepath.Join(t.TempDir(), "perms.json")
	if err := store.SaveFile(path); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}

	reloaded := perm.New(nil)
	if err := reloaded.LoadFile(path); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if !reloaded.Has(alice, "shop.sell") || reloaded.Has(alice, "shop.admin") || reloaded.Has(bob, "server.stop") {
		t.Fatal("reloaded permissions did not match saved state")
	}
}

type handleStandInSource struct {
	handle *world.EntityHandle
	name   string
}

func (s handleStandInSource) Name() string                      { return s.name }
func (s handleStandInSource) Position() mgl64.Vec3              { return mgl64.Vec3{} }
func (s handleStandInSource) PermissionLevel() cmd.Level        { return cmd.LevelGameMaster }
func (s handleStandInSource) SendCommandOutput(*cmd.Output)     {}
func (s handleStandInSource) EntityHandle() *world.EntityHandle { return s.handle }

func TestRequireEvaluatesPlayerStandInSource(t *testing.T) {
	w := world.Config{Synchronous: true, RandomTickSpeed: -1}.New()
	defer w.Close()

	store := perm.New(nil)
	require := store.Require("admin.ban")

	var standIn handleStandInSource
	var id string
	<-w.Exec(func(tx *world.Tx) {
		p := tx.AddEntity(world.EntitySpawnOpts{Position: mgl64.Vec3{0, 64, 0}}.New(player.Type, player.Config{
			Name:     "Guest",
			Position: mgl64.Vec3{0, 64, 0},
			GameMode: world.GameModeCreative,
		})).(*player.Player)
		standIn = handleStandInSource{handle: p.H(), name: p.Name()}
		id = p.UUID().String()
	})

	if require(standIn) {
		t.Fatal("stand-in player without permission bypassed Require")
	}
	store.Grant(id, "admin.ban")
	if !require(standIn) {
		t.Fatal("stand-in player with granted permission was denied")
	}
	store.Grant(id, "-admin.ban")
	if require(standIn) {
		t.Fatal("stand-in player with negated permission was allowed")
	}
}

func TestLoadFileSanitizesNilEntriesAndNodes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "malformed.json")
	if err := os.WriteFile(path, []byte(`{
		"default_group": "member",
		"groups": {"broken": null, "member": {}},
		"subjects": {"bad": null, "u1": {}}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := perm.New(nil)
	if err := store.LoadFile(path); err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	store.GrantGroup("member", "chat.send")
	store.Grant("u1", "home.use")
	if !store.Has("u1", "chat.send") || !store.Has("u1", "home.use") {
		t.Fatal("expected sanitized group and subject maps to work without panic")
	}
}
