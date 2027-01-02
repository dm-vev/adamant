package scoreboard

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// BossBar is a server-wide named boss bar.
type BossBar struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Value   float64  `json:"value"`
	Max     float64  `json:"max"`
	Color   string   `json:"color"`
	Visible bool     `json:"visible"`
	Players []string `json:"players,omitempty"`
}

func (bar BossBar) clone() BossBar {
	bar.Players = slices.Clone(bar.Players)
	return bar
}

// AddBossBar registers a new boss bar.
func (m *Model) AddBossBar(bar BossBar) error {
	if bar.ID == "" || bar.Name == "" ||
		math.IsNaN(bar.Max) || math.IsInf(bar.Max, 0) ||
		math.IsNaN(bar.Value) || math.IsInf(bar.Value, 0) ||
		bar.Max <= 0 || bar.Value < 0 || bar.Value > bar.Max {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.BossBars[bar.ID] != nil {
		return ErrExists
	}
	stored := bar.clone()
	m.BossBars[bar.ID] = &stored
	return nil
}

// RemoveBossBar removes a boss bar by identifier.
func (m *Model) RemoveBossBar(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.BossBars[id] == nil {
		return false
	}
	delete(m.BossBars, id)
	return true
}

// BossBar returns a copy of a boss bar.
func (m *Model) BossBar(id string) (BossBar, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	bar := m.BossBars[id]
	if bar == nil {
		return BossBar{}, false
	}
	return bar.clone(), true
}

// ModifyBossBar updates a named boss bar property.
func (m *Model) ModifyBossBar(id, property, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	bar := m.BossBars[id]
	if bar == nil {
		return ErrNotFound
	}
	switch property {
	case "name":
		if value == "" {
			return ErrInvalid
		}
		bar.Name = value
	case "value":
		v, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > bar.Max {
			return ErrInvalid
		}
		bar.Value = v
	case "max":
		v, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v < bar.Value {
			return ErrInvalid
		}
		bar.Max = v
	case "color":
		switch value {
		case "pink", "blue", "red", "green", "yellow", "purple", "white":
			bar.Color = value
		default:
			return ErrInvalid
		}
	case "visible":
		v, err := strconv.ParseBool(value)
		if err != nil {
			return ErrInvalid
		}
		bar.Visible = v
	case "players":
		if value == "" || value == "*" {
			bar.Players = nil
		} else {
			bar.Players = strings.Split(value, ",")
		}
	default:
		return ErrInvalid
	}
	return nil
}
