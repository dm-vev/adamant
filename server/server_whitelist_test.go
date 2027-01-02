package server

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWhitelistUnavailable(t *testing.T) {
	srv := &Server{}
	if srv.WhitelistEnabled() {
		t.Fatal("a server without a whitelist reports it enabled")
	}
	_, add := srv.WhitelistAdd("Alice")
	_, remove := srv.WhitelistRemove("Alice")
	_, entries := srv.WhitelistEntries()
	for _, err := range []error{add, remove, entries, srv.WhitelistSetEnabled(true), srv.WhitelistReload()} {
		if !errors.Is(err, ErrWhitelistUnavailable) {
			t.Errorf("whitelist error = %v, want ErrWhitelistUnavailable", err)
		}
	}
}

func TestWhitelistReloadFailureKeepsEntries(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "lists")
	wl, err := LoadWhitelist(filepath.Join(parent, "white-list.txt"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{whitelist: wl}
	for _, op := range []func(string) (bool, error){srv.WhitelistAdd, srv.WhitelistRemove} {
		if changed, err := op("  "); changed || !errors.Is(err, ErrWhitelistInvalidName) {
			t.Errorf("empty name: changed = %t, err = %v", changed, err)
		}
	}
	if added, err := srv.WhitelistAdd("Alice"); err != nil || !added {
		t.Fatalf("add: %t, %v", added, err)
	}
	before, _ := srv.WhitelistEntries()
	// The file is missing and the dangling link prevents re-creation.
	if err := os.Rename(parent, filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing"), parent); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := srv.WhitelistReload(); err == nil {
		t.Fatal("reload succeeded with an unwritable folder")
	}
	after, err := srv.WhitelistEntries()
	if err != nil || !slices.Equal(before, after) {
		t.Errorf("entries after failed reload = %q, %v, want %q", after, err, before)
	}
}

func TestWhitelistConcurrentUpdates(t *testing.T) {
	wl, err := LoadWhitelist(filepath.Join(t.TempDir(), "white-list.txt"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{whitelist: wl}
	type result struct {
		added bool
		err   error
	}
	results := make(chan result, 3)
	for _, name := range []string{"Alice", " ALICE "} {
		go func() {
			added, err := srv.WhitelistAdd(name)
			results <- result{added, err}
		}()
	}
	go func() { results <- result{err: srv.WhitelistReload()} }()
	var writes int
	for range 3 {
		r := <-results
		if r.err != nil {
			t.Error(r.err)
		}
		if r.added {
			writes++
		}
	}
	entries, err := srv.WhitelistEntries()
	if err != nil || writes != 1 || !slices.Equal(entries, []string{"alice"}) {
		t.Fatalf("writes = %d, entries = %q, err = %v", writes, entries, err)
	}
	entries[0] = "changed"
	if got, err := srv.WhitelistEntries(); err != nil || !slices.Equal(got, []string{"alice"}) {
		t.Errorf("mutation of entries affected whitelist: %q, %v", got, err)
	}
}
