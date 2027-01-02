package scoreboard

import (
	"errors"
	"sort"
	"sync"
)

// Criteria identifies the source used to update an objective's scores.
type Criteria string

const (
	Dummy           Criteria = "dummy"
	Trigger         Criteria = "trigger"
	Health          Criteria = "health"
	DeathCount      Criteria = "deathCount"
	PlayerKillCount Criteria = "playerKillCount"
	TotalKillCount  Criteria = "totalKillCount"
	Level           Criteria = "level"
	Food            Criteria = "food"
	XP              Criteria = "xp"
	Air             Criteria = "air"
	Armor           Criteria = "armor"
)

var CriteriaNames = []Criteria{Dummy, Trigger, Health, DeathCount, PlayerKillCount, TotalKillCount, Level, Food, XP, Air, Armor}

// Objective is a named collection of entity scores.
type Objective struct {
	Name        string         `json:"name"`
	DisplayName string         `json:"display_name"`
	Criteria    Criteria       `json:"criteria"`
	Scores      map[string]int `json:"scores"`
}

// Model stores objectives, teams and boss bars. Its methods are safe for concurrent use.
type Model struct {
	mu                sync.RWMutex
	Objectives        map[string]*Objective      `json:"objectives"`
	Teams             map[string]*Team           `json:"teams"`
	Displays          map[string]string          `json:"displays"`
	BossBars          map[string]*BossBar        `json:"bossbars"`
	TriggerEnabled    map[string]bool            `json:"trigger_enabled,omitempty"`
	ObjectiveTriggers map[string]map[string]bool `json:"objective_triggers,omitempty"`

	version      uint64
	sidebarCache struct {
		valid   bool
		version uint64
		ok      bool
		title   string
		lines   []string
	}
}

func NewModel() *Model {
	return &Model{
		Objectives:        map[string]*Objective{},
		Teams:             map[string]*Team{},
		Displays:          map[string]string{},
		BossBars:          map[string]*BossBar{},
		TriggerEnabled:    map[string]bool{},
		ObjectiveTriggers: map[string]map[string]bool{},
	}
}

// Version returns the monotonic mutation counter used to invalidate caches.
func (m *Model) Version() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.version
}

func (m *Model) bumpLocked() {
	m.version++
	m.sidebarCache.valid = false
}

var ErrExists = errors.New("already exists")
var ErrNotFound = errors.New("not found")
var ErrInvalid = errors.New("invalid value")

func (m *Model) AddObjective(name, display string, criteria Criteria) error {
	if name == "" || len(name) > 16 || display == "" {
		return ErrInvalid
	}
	valid := false
	for _, c := range CriteriaNames {
		if criteria == c {
			valid = true
			break
		}
	}
	if !valid {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Objectives[name] != nil {
		return ErrExists
	}
	m.Objectives[name] = &Objective{Name: name, DisplayName: display, Criteria: criteria, Scores: map[string]int{}}
	m.bumpLocked()
	return nil
}

func (m *Model) RemoveObjective(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Objectives[name] == nil {
		return false
	}
	delete(m.Objectives, name)
	delete(m.ObjectiveTriggers, name)
	for slot, objective := range m.Displays {
		if objective == name {
			delete(m.Displays, slot)
		}
	}
	m.bumpLocked()
	return true
}

func (m *Model) Objective(name string) (Objective, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	o := m.Objectives[name]
	if o == nil {
		return Objective{}, false
	}
	copy := *o
	copy.Scores = make(map[string]int, len(o.Scores))
	for n, s := range o.Scores {
		copy.Scores[n] = s
	}
	return copy, true
}

func (m *Model) ObjectiveNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.Objectives))
	for n := range m.Objectives {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
