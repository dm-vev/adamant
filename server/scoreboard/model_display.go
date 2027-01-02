package scoreboard

import (
	"slices"
	"sort"
	"strconv"
)

// Sidebar returns up to 15 lines, highest score first, with ties ordered by holder.
// The rendered result is cached by Model.version so repeated reads do not
// re-sort unchanged scores.
func (m *Model) Sidebar() (title string, lines []string, ok bool) {
	m.mu.RLock()
	if m.sidebarCache.valid && m.sidebarCache.version == m.version {
		title, lines, ok = m.sidebarCache.title, slices.Clone(m.sidebarCache.lines), m.sidebarCache.ok
		m.mu.RUnlock()
		return title, lines, ok
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sidebarCache.valid && m.sidebarCache.version == m.version {
		return m.sidebarCache.title, slices.Clone(m.sidebarCache.lines), m.sidebarCache.ok
	}
	name, exists := m.Displays["sidebar"]
	if !exists {
		m.sidebarCache.valid, m.sidebarCache.version, m.sidebarCache.ok = true, m.version, false
		m.sidebarCache.title, m.sidebarCache.lines = "", nil
		return "", nil, false
	}
	o := m.Objectives[name]
	if o == nil {
		m.sidebarCache.valid, m.sidebarCache.version, m.sidebarCache.ok = true, m.version, false
		m.sidebarCache.title, m.sidebarCache.lines = "", nil
		return "", nil, false
	}
	holders := make([]string, 0, len(o.Scores))
	for holder := range o.Scores {
		holders = append(holders, holder)
	}
	sort.Slice(holders, func(i, j int) bool {
		if o.Scores[holders[i]] != o.Scores[holders[j]] {
			return o.Scores[holders[i]] > o.Scores[holders[j]]
		}
		return holders[i] < holders[j]
	})
	if len(holders) > 15 {
		holders = holders[:15]
	}
	cached := make([]string, len(holders))
	for i, holder := range holders {
		cached[i] = holder + ": " + strconv.Itoa(o.Scores[holder])
	}
	m.sidebarCache.valid = true
	m.sidebarCache.version = m.version
	m.sidebarCache.ok = true
	m.sidebarCache.title = o.DisplayName
	m.sidebarCache.lines = cached
	return o.DisplayName, slices.Clone(cached), true
}

func (m *Model) SetDisplay(slot, objective string) error {
	if slot != "list" && slot != "sidebar" && slot != "belowName" {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if objective != "" && m.Objectives[objective] == nil {
		return ErrNotFound
	}
	if objective == "" {
		delete(m.Displays, slot)
	} else {
		m.Displays[slot] = objective
	}
	m.bumpLocked()
	return nil
}

// DisplayObjective returns the objective assigned to a display slot.
func (m *Model) DisplayObjective(slot string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	name, ok := m.Displays[slot]
	return name, ok
}
