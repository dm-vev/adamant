package server

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm-vev/adamant/server/config"
	"github.com/dm-vev/adamant/server/world"
)

func TestUserConfigNoDimensions(t *testing.T) {
	t.Chdir(t.TempDir())
	uc := DefaultConfig()
	uc.World.DisableOverworld, uc.World.DisableNether, uc.World.DisableEnd = true, true, true
	uc.Players.MaxCount = -1
	var p config.Problems
	uc.Check(&p)
	if err := p.Err(false); err == nil || !strings.Contains(err.Error(), "dimension") || !strings.Contains(err.Error(), "Players.MaxCount") {
		t.Fatalf("Check did not report both problems: %v", err)
	}
	uc.Players.MaxCount = 0
	conf, err := uc.Config(nil)
	if err == nil {
		if conf.PlayerProvider != nil {
			_ = conf.PlayerProvider.Close()
		}
		if conf.WorldProvider != nil {
			_ = conf.WorldProvider.Close()
		}
		t.Fatal("Config accepted a world with no enabled dimension")
	}
	for _, path := range []string{uc.World.Folder, uc.Whitelist.File} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Config touched %q before validation: %v", path, err)
		}
	}
}

func TestConfigNoDimensionsBeforeListeners(t *testing.T) {
	called := false
	conf := Config{
		Log:              slog.New(slog.DiscardHandler),
		DisableOverworld: true, DisableNether: true, DisableEnd: true,
		Listeners: []func(Config, Host) (Listener, error){func(Config, Host) (Listener, error) {
			called = true
			return nil, nil
		}},
	}
	defer func() {
		if r := recover(); r != "config: at least one dimension must remain enabled" {
			t.Fatalf("New panic = %v", r)
		}
		if called {
			t.Error("New opened a listener before checking the dimensions")
		}
	}()
	conf.New()
}

func TestUserConfigDimensionFallback(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		name          string
		disableNether bool
		want          world.Dimension
		warn          bool
	}{
		{"  DEFAULT ", false, world.Nether, false},
		{" Hell ", true, world.End, false},
		{" the_END ", false, world.End, false},
		{"unknown", false, world.Nether, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uc := DefaultConfig()
			uc.World.SaveData, uc.Players.SaveData, uc.Audit.Enabled = false, false, false
			uc.World.DisableOverworld, uc.World.DisableNether = true, tc.disableNether
			uc.World.DefaultDimension = tc.name
			var p config.Problems
			uc.Check(&p)
			if p.Err(false) != nil || (p.Err(true) != nil) != tc.warn {
				t.Fatalf("unexpected validation results: %v", p.List())
			}
			conf, err := uc.Config(slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			conf.Generator = func(world.Dimension, int64) world.Generator { return world.NopGenerator{} }
			srv := conf.New()
			closeWorlds(t, srv)
			if got := srv.World().Dimension(); got != tc.want || srv.dimension(world.Overworld) != srv.World() {
				t.Errorf("default dimension = %v, want %v and fallback to it", got, tc.want)
			}
		})
	}
}

func TestUserConfigBackupFolder(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, tc := range []struct {
		world, backup string
		inside        bool
	}{
		{"world", "world", true},
		{"world", " world/copies ", true},
		{"world", "world/../world/copies", true},
		{"world", filepath.Join(dir, "world", "..copies"), true},
		{"world", "worlds", false},
		{"world", "world/../backups", false},
		{"world", "../world", false},
		{"backups", "   ", true},
		{"", "backups", true},
	} {
		t.Run(tc.world+"_"+tc.backup, func(t *testing.T) {
			uc := DefaultConfig()
			uc.World.Folder, uc.Backup.Folder = tc.world, tc.backup
			var p config.Problems
			uc.Check(&p)
			if err := p.Err(false); (err != nil) != tc.inside || (err != nil && !strings.Contains(err.Error(), "inside World.Folder")) {
				t.Errorf("world = %q, effective backup = %q, inside = %t, error = %v", tc.world, uc.backupConfig().Folder, tc.inside, err)
			}
		})
	}
}

func TestConfigInside(t *testing.T) {
	dir := t.TempDir()
	w := filepath.Join(dir, "world")
	if !inside(w, w) {
		t.Error("a folder must contain itself")
	}
	if inside(filepath.Join(dir, "world2"), w) {
		t.Error("a shared name prefix does not make a sibling a child")
	}
}

func TestUserConfigBackupSymlink(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.MkdirAll("data/copies", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("data", "alias"); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink("data/copies", "backups"); err != nil {
		t.Fatal(err)
	}
	if inside("data", "backups") {
		t.Error("a symlink to a child does not contain its parent")
	}
	for _, pair := range [][2]string{
		{"data", "backups"},
		{"alias", "data/copies"},
		{"alias", "backups"},
		{"data", "alias/copies"},
		{"alias", "data/new/copies"},
		{"data/new", "alias/new/copies"},
	} {
		if !inside(pair[1], pair[0]) {
			t.Errorf("inside(%q, %q) = false, want true", pair[1], pair[0])
		}
		uc := DefaultConfig()
		uc.World.Folder, uc.Backup.Folder = pair[0], pair[1]
		var p config.Problems
		uc.Check(&p)
		if err := p.Err(false); err == nil || !strings.Contains(err.Error(), "inside World.Folder") {
			t.Errorf("world = %q, backup = %q, error = %v", pair[0], pair[1], err)
		}
	}
}
