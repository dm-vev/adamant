package scoreboard

import (
	"encoding/json"
	"math"
	"testing"
)

func TestObjectiveScoreOperations(t *testing.T) {
	m := NewModel()
	if err := m.AddObjective("points", "Points", Dummy); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScore("points", "Ada", 7); err != nil {
		t.Fatal(err)
	}
	if got, err := m.AddScore("points", "Ada", -2); err != nil || got != 5 {
		t.Fatalf("AddScore() = %d, %v; want 5, nil", got, err)
	}
	if got, ok := m.Score("points", "Ada"); !ok || got != 5 {
		t.Fatalf("Score() = %d, %v; want 5, true", got, ok)
	}
}

func TestTeamJoinLeave(t *testing.T) {
	m := NewModel()
	if err := m.AddTeam("red", "Red"); err != nil {
		t.Fatal(err)
	}
	if err := m.AddTeam("blue", "Blue"); err != nil {
		t.Fatal(err)
	}
	if err := m.JoinTeam("red", "Alex"); err != nil {
		t.Fatal(err)
	}
	if err := m.JoinTeam("blue", "Alex"); err != nil {
		t.Fatal(err)
	}
	if team, ok := m.TeamFor("Alex"); !ok || team.Name != "blue" {
		t.Fatalf("TeamFor() = %q, %v; want blue, true", team.Name, ok)
	}
	if removed := m.LeaveTeam("Alex"); removed != 1 {
		t.Fatalf("LeaveTeam() = %d; want 1", removed)
	}
}

func TestTriggerEnableAndUse(t *testing.T) {
	m := NewModel()
	if err := m.AddObjective("triggered", "Triggered", Trigger); err != nil {
		t.Fatal(err)
	}
	if err := m.AddObjective("other", "Other", Trigger); err != nil {
		t.Fatal(err)
	}
	if err := m.TriggerUse("triggered", "Ada"); err == nil {
		t.Fatal("TriggerUse succeeded before enable")
	}
	m.SetTriggerEnabledFor("triggered", "Ada", true)
	if m.TriggerIsEnabledFor("other", "Ada") {
		t.Fatal("enabling one trigger objective enabled another")
	}
	if err := m.TriggerUse("other", "Ada"); err == nil {
		t.Fatal("TriggerUse succeeded on unenabled objective")
	}
	// Deprecated unscoped SetTriggerEnabled(entity, true) must not enable triggers globally.
	m.SetTriggerEnabled("Ada", true)
	if err := m.TriggerUse("other", "Ada"); err == nil {
		t.Fatal("legacy SetTriggerEnabled enabled objective globally")
	}
	if err := m.TriggerUse("triggered", "Ada"); err != nil {
		t.Fatalf("TriggerUse failed: %v", err)
	}
	if got, ok := m.Score("triggered", "Ada"); !ok || got != 1 {
		t.Fatalf("Score() = %d, %v; want 1, true", got, ok)
	}
	if m.TriggerIsEnabledFor("triggered", "Ada") || m.TriggerIsEnabled("Ada") {
		t.Fatal("trigger remained enabled after use")
	}
}

func TestModelJSONRoundTrip(t *testing.T) {
	m := NewModel()
	if err := m.AddObjective("points", "Points", Dummy); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScore("points", "fake", 11); err != nil {
		t.Fatal(err)
	}
	if err := m.AddTeam("red", "Red"); err != nil {
		t.Fatal(err)
	}
	if err := m.JoinTeam("red", "fake"); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var reopened Model
	if err := json.Unmarshal(data, &reopened); err != nil {
		t.Fatal(err)
	}
	if score, ok := reopened.Score("points", "fake"); !ok || score != 11 {
		t.Fatalf("reopened score = %d, %v; want 11, true", score, ok)
	}
	if team, ok := reopened.TeamFor("fake"); !ok || team.Name != "red" {
		t.Fatalf("reopened team = %q, %v; want red, true", team.Name, ok)
	}
}

func TestModelUnmarshalJSONSanitizesNilEntriesAndMaps(t *testing.T) {
	var m Model
	raw := []byte(`{
		"objectives": {"gone": null, "pts": {"name": "pts", "display_name": "Pts", "criteria": "trigger"}},
		"teams": {"gone": null, "red": {"name": "red"}},
		"bossbars": {"gone": null, "kept": {"id": "kept", "name": "Bar", "max": 1}},
		"objective_triggers": {"pts": null}
	}`)
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if _, exists := m.Objectives["gone"]; exists {
		t.Fatal("nil objective entry was not pruned")
	}
	if _, exists := m.Teams["gone"]; exists {
		t.Fatal("nil team entry was not pruned")
	}
	if _, exists := m.BossBars["gone"]; exists {
		t.Fatal("nil bossbar entry was not pruned")
	}
	if bar, ok := m.BossBar("kept"); !ok || bar.Name != "Bar" {
		t.Fatal("valid bossbar entry was lost")
	}
	if err := m.SetScore("pts", "Ada", 5); err != nil {
		t.Fatalf("SetScore: %v", err)
	}
	if err := m.JoinTeam("red", "Ada"); err != nil {
		t.Fatalf("JoinTeam: %v", err)
	}
	m.SetTriggerEnabledFor("pts", "Ada", true)
	if !m.TriggerIsEnabledFor("pts", "Ada") {
		t.Fatal("expected trigger to be enabled after sanitizing nil inner map")
	}
}

func TestScoreOperation(t *testing.T) {
	m := NewModel()
	for _, name := range []string{"a", "b"} {
		if err := m.AddObjective(name, name, Dummy); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SetScore("a", "Ada", 9); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScore("b", "Ada", 4); err != nil {
		t.Fatal(err)
	}
	if err := m.Operate("a", "Ada", "-=", "b", "Ada"); err != nil {
		t.Fatal(err)
	}
	if got, ok := m.Score("a", "Ada"); !ok || got != 5 {
		t.Fatalf("score after operation = %d, %v; want 5, true", got, ok)
	}
}

func TestBossBarRejectsNonFinite(t *testing.T) {
	m := NewModel()
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := m.AddBossBar(BossBar{ID: "bad", Name: "Bad", Value: bad, Max: 10}); err == nil {
			t.Fatalf("AddBossBar accepted Value=%v", bad)
		}
		if err := m.AddBossBar(BossBar{ID: "bad", Name: "Bad", Value: 0, Max: bad}); err == nil {
			t.Fatalf("AddBossBar accepted Max=%v", bad)
		}
	}
	if err := m.AddBossBar(BossBar{ID: "ok", Name: "OK", Value: 5, Max: 10}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"NaN", "Inf", "+Inf", "-Inf"} {
		if err := m.ModifyBossBar("ok", "value", bad); err == nil {
			t.Fatalf("ModifyBossBar value accepted %q", bad)
		}
		if err := m.ModifyBossBar("ok", "max", bad); err == nil {
			t.Fatalf("ModifyBossBar max accepted %q", bad)
		}
	}
}

func TestSidebarCacheInvalidation(t *testing.T) {
	m := NewModel()
	if err := m.AddObjective("pts", "Points", Dummy); err != nil {
		t.Fatal(err)
	}
	if err := m.SetDisplay("sidebar", "pts"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScore("pts", "Ada", 3); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScore("pts", "Bob", 7); err != nil {
		t.Fatal(err)
	}
	v1 := m.Version()
	title, lines, ok := m.Sidebar()
	if !ok || title != "Points" || len(lines) != 2 || lines[0] != "Bob: 7" || lines[1] != "Ada: 3" {
		t.Fatalf("Sidebar() = %q, %v, %v", title, lines, ok)
	}
	// Mutating returned slice must not corrupt cached sidebar.
	lines[0] = "MUTATED"
	_, lines2, _ := m.Sidebar()
	if lines2[0] != "Bob: 7" {
		t.Fatalf("Sidebar cache corrupted by caller mutation: %v", lines2)
	}
	if err := m.SetScore("pts", "Ada", 10); err != nil {
		t.Fatal(err)
	}
	if m.Version() <= v1 {
		t.Fatalf("Version did not advance: %d <= %d", m.Version(), v1)
	}
	_, lines3, ok := m.Sidebar()
	if !ok || lines3[0] != "Ada: 10" || lines3[1] != "Bob: 7" {
		t.Fatalf("Sidebar after update = %v, %v", lines3, ok)
	}
}
