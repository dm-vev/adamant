package scoreboard

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"testing"
)

func TestObjectiveRemovalClearsOnlyItsDisplaysAndTriggers(t *testing.T) {
	m := NewModel()
	for _, name := range []string{"vote", "other"} {
		if err := m.AddObjective(name, name, Trigger); err != nil {
			t.Fatal(err)
		}
		m.SetTriggerEnabledFor(name, "Ada", true)
	}
	for slot, objective := range map[string]string{"sidebar": "vote", "belowName": "vote", "list": "other"} {
		if err := m.SetDisplay(slot, objective); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SetDisplay("sidebar", "missing"); err != ErrNotFound {
		t.Fatalf("unknown objective returned %v", err)
	}
	if err := m.SetDisplay("bad", "vote"); err != ErrInvalid {
		t.Fatalf("unknown display slot returned %v", err)
	}

	// The cutoff splits a tie, regardless of insertion or map iteration order.
	for _, name := range "ponmlkjihgfedcba" {
		if err := m.SetScore("vote", string(name), 5); err != nil {
			t.Fatal(err)
		}
	}
	var want []string
	for _, name := range "abcdefghijklmno" {
		want = append(want, string(name)+": 5")
	}
	if title, lines, ok := m.Sidebar(); !ok || title != "vote" || !slices.Equal(lines, want) {
		t.Fatalf("sidebar before removal = %q %v %v", title, lines, ok)
	}
	if !m.RemoveObjective("vote") || m.RemoveObjective("vote") {
		t.Fatal("only the first removal should succeed")
	}
	for _, slot := range []string{"sidebar", "belowName"} {
		if _, ok := m.DisplayObjective(slot); ok {
			t.Errorf("removed objective still displayed in %s", slot)
		}
	}
	if _, _, ok := m.Sidebar(); ok {
		t.Error("sidebar still cached after removal")
	}
	if name, ok := m.DisplayObjective("list"); !ok || name != "other" {
		t.Errorf("unrelated list display = %q %v", name, ok)
	}
	if m.TriggerIsEnabledFor("vote", "Ada") || !m.TriggerIsEnabledFor("other", "Ada") {
		t.Error("trigger cleanup did not follow objective ownership")
	}
}

func TestObjectiveAndTeamSnapshotsAreIndependent(t *testing.T) {
	m := NewModel()
	if err := m.AddObjective("pts", "Points", Dummy); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScore("pts", "Ada", 42); err != nil {
		t.Fatal(err)
	}
	if err := m.AddTeam("red", "Red"); err != nil {
		t.Fatal(err)
	}
	if err := m.JoinTeam("red", "Ada", "Bob"); err != nil {
		t.Fatal(err)
	}
	objective, found := m.Objective("pts")
	scores := m.HolderScores("Ada")
	if !found || objective.Scores["Ada"] != 42 || scores["pts"] != 42 {
		t.Fatal("missing score in snapshot")
	}
	team, byName := m.Team("red")
	byMember, found := m.TeamFor("Ada")
	if !byName || !found || !team.Members["Ada"] || !byMember.Members["Bob"] {
		t.Fatal("missing team member in snapshot")
	}
	delete(objective.Scores, "Ada")
	delete(scores, "pts")
	delete(team.Members, "Ada")
	delete(byMember.Members, "Bob")
	if score, ok := m.Score("pts", "Ada"); !ok || score != 42 {
		t.Fatalf("snapshot changed score to %d %v", score, ok)
	}
	if got, ok := m.TeamFor("Ada"); !ok || !got.Members["Bob"] {
		t.Fatalf("snapshot changed team membership to %v", got.Members)
	}
	if !m.ResetHolder("Ada") || len(m.Holders()) != 0 {
		t.Fatal("holder still present after reset")
	}
	if count := m.LeaveTeam("Ada", "Ada"); count != 1 {
		t.Fatalf("duplicate leave removed %d members, want 1", count)
	}
	if !m.RemoveTeam("red") {
		t.Fatal("team removal failed")
	}
	if _, ok := m.TeamFor("Bob"); ok {
		t.Fatal("removed team still found by member")
	}
}

func TestBossBarBoundsAndPlayerReplacement(t *testing.T) {
	m := NewModel()
	if err := m.AddBossBar(BossBar{ID: "bar", Name: "Bar", Value: 5, Max: 5, Players: []string{"Ada"}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ property, value string }{
		{"value", "-1"}, {"value", "6"}, {"max", "0"}, {"max", "4"},
	} {
		if err := m.ModifyBossBar("bar", tc.property, tc.value); err != ErrInvalid {
			t.Errorf("%s=%s returned %v, want ErrInvalid", tc.property, tc.value, err)
		}
	}
	old, ok := m.BossBar("bar")
	if !ok || old.Value != 5 || old.Max != 5 {
		t.Fatalf("invalid update changed bar: %+v", old)
	}
	if err := m.ModifyBossBar("bar", "players", "Bob,Cal"); err != nil {
		t.Fatal(err)
	}
	updated, ok := m.BossBar("bar")
	if !ok || !slices.Equal(old.Players, []string{"Ada"}) || !slices.Equal(updated.Players, []string{"Bob", "Cal"}) {
		t.Fatalf("players before and after replacement = %v and %v", old.Players, updated.Players)
	}
}

func TestBossBarPlayerListIsolation(t *testing.T) {
	m := NewModel()
	players := []string{"Ada", "Bob"}
	if err := m.AddBossBar(BossBar{ID: "bar", Name: "Bar", Max: 1, Players: players}); err != nil {
		t.Fatal(err)
	}
	players[0] = "changed input"
	first, ok := m.BossBar("bar")
	if !ok || !slices.Equal(first.Players, []string{"Ada", "Bob"}) {
		t.Fatalf("stored players changed with input: %v", first.Players)
	}
	first.Players[1] = "changed output"
	second, ok := m.BossBar("bar")
	if !ok || !slices.Equal(second.Players, []string{"Ada", "Bob"}) {
		t.Fatalf("stored players changed with snapshot: %v", second.Players)
	}
	if err := m.ModifyBossBar("bar", "players", "Cal,Dee"); err != nil {
		t.Fatal(err)
	}
	updated, ok := m.BossBar("bar")
	if !ok || len(updated.Players) != 2 {
		t.Fatalf("missing replacement players: %v", updated.Players)
	}
	updated.Players[0] = "changed replacement"
	stored, ok := m.BossBar("bar")
	if !ok || !slices.Equal(stored.Players, []string{"Cal", "Dee"}) {
		t.Fatalf("replacement players changed with snapshot: %v", stored.Players)
	}
}

func TestScoreIntegerBoundsAndRejectedOperations(t *testing.T) {
	m := NewModel()
	if err := m.AddObjective("pts", "Points", Dummy); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScore("pts", "A", math.MaxInt); err != nil {
		t.Fatal(err)
	}
	// Scores use native int arithmetic, including its overflow behavior.
	if got, err := m.AddScore("pts", "A", 1); err != nil || got != math.MinInt {
		t.Fatalf("MaxInt + 1 = %d, %v", got, err)
	}
	if err := m.SetScore("pts", "B", 0); err != nil {
		t.Fatal(err)
	}
	version := m.Version()
	for _, op := range []string{"/=", "%=", "bad"} {
		if err := m.Operate("pts", "A", op, "pts", "B"); err != ErrInvalid {
			t.Errorf("%s returned %v, want ErrInvalid", op, err)
		}
	}
	if got, ok := m.Score("pts", "A"); !ok || got != math.MinInt || m.Version() != version {
		t.Fatal("rejected operation changed score or version")
	}
}

func TestModelJSONReloadReplacesCachedSidebarAtomically(t *testing.T) {
	m := NewModel()
	if err := m.AddObjective("pts", "Points", Dummy); err != nil {
		t.Fatal(err)
	}
	if err := m.SetDisplay("sidebar", "pts"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScore("pts", "Ada", math.MaxInt); err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	m.ResetScore("pts", "Ada")
	if _, lines, ok := m.Sidebar(); !ok || len(lines) != 0 {
		t.Fatal("expected an empty sidebar before reload")
	}
	version := m.Version()
	if err := json.Unmarshal(saved, m); err != nil {
		t.Fatal(err)
	}
	if m.Version() <= version {
		t.Fatal("reload did not invalidate the old version")
	}
	version = m.Version()
	bad := []byte(`{"objectives":{"pts":{"scores":{"Ada":9223372036854775808}}}}`)
	if err := json.Unmarshal(bad, m); err == nil || m.Version() != version {
		t.Fatal("overflowing score should fail without replacing the model")
	}
	if got, ok := m.Score("pts", "Ada"); !ok || got != math.MaxInt {
		t.Fatalf("stored score = %d %v", got, ok)
	}
	if _, lines, ok := m.Sidebar(); !ok || !slices.Equal(lines, []string{"Ada: " + strconv.Itoa(math.MaxInt)}) {
		t.Fatalf("sidebar after reload = %v %v", lines, ok)
	}
}
