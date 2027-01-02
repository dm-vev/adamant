package scoreboard

import "sort"

func (m *Model) SetScore(objective, entity string, value int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.Objectives[objective]
	if o == nil {
		return ErrNotFound
	}
	if entity == "" {
		return ErrInvalid
	}
	o.Scores[entity] = value
	m.bumpLocked()
	return nil
}

func (m *Model) Score(objective, entity string) (int, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	o := m.Objectives[objective]
	if o == nil {
		return 0, false
	}
	v, ok := o.Scores[entity]
	return v, ok
}

func (m *Model) AddScore(objective, entity string, delta int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.Objectives[objective]
	if o == nil {
		return 0, ErrNotFound
	}
	if entity == "" {
		return 0, ErrInvalid
	}
	o.Scores[entity] += delta
	m.bumpLocked()
	return o.Scores[entity], nil
}

func (m *Model) ResetScore(objective, entity string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.Objectives[objective]
	if o == nil {
		return false
	}
	if entity == "" {
		clear(o.Scores)
		m.bumpLocked()
		return true
	}
	_, ok := o.Scores[entity]
	delete(o.Scores, entity)
	if ok {
		m.bumpLocked()
	}
	return ok
}

// Holders returns every score holder tracked by any objective, sorted.
func (m *Model) Holders() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := map[string]struct{}{}
	for _, o := range m.Objectives {
		for holder := range o.Scores {
			seen[holder] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for holder := range seen {
		out = append(out, holder)
	}
	sort.Strings(out)
	return out
}

// HolderScores returns the holder's score in each objective that tracks it.
func (m *Model) HolderScores(holder string) map[string]int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]int{}
	for name, o := range m.Objectives {
		if v, ok := o.Scores[holder]; ok {
			out[name] = v
		}
	}
	return out
}

// ResetHolder removes the holder from every objective, as `scoreboard
// players reset <holder>` without an objective does.
func (m *Model) ResetHolder(holder string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	removed := false
	for _, o := range m.Objectives {
		if _, ok := o.Scores[holder]; ok {
			delete(o.Scores, holder)
			removed = true
		}
	}
	if removed {
		m.bumpLocked()
	}
	return removed
}

// SetCriteria sets holder's score in every objective tracking the criteria,
// as Scoreboard.forAllObjectives does for player stat updates.
func (m *Model) SetCriteria(c Criteria, holder string, value int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for _, o := range m.Objectives {
		if o.Criteria == c {
			if cur, ok := o.Scores[holder]; !ok || cur != value {
				o.Scores[holder] = value
				changed = true
			}
		}
	}
	if changed {
		m.bumpLocked()
	}
}

// AddCriteria increments holder's score in every objective tracking c.
func (m *Model) AddCriteria(c Criteria, holder string, delta int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for _, o := range m.Objectives {
		if o.Criteria == c {
			o.Scores[holder] += delta
			changed = true
		}
	}
	if changed {
		m.bumpLocked()
	}
}

// TracksCriteria reports whether any objective uses a gameplay criteria, so
// callers can skip per-tick updates when none exist.
func (m *Model) TracksCriteria() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, o := range m.Objectives {
		if o.Criteria != Dummy && o.Criteria != Trigger {
			return true
		}
	}
	return false
}

// Operate applies an operation atomically to two stored scores.
func (m *Model) Operate(targetObjective, target, operator, sourceObjective, source string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	dst, src := m.Objectives[targetObjective], m.Objectives[sourceObjective]
	if dst == nil || src == nil {
		return ErrNotFound
	}
	a, aOK := dst.Scores[target]
	b, bOK := src.Scores[source]
	if !aOK || !bOK {
		return ErrNotFound
	}
	switch operator {
	case "=":
		dst.Scores[target] = b
	case "+=":
		dst.Scores[target] = a + b
	case "-=":
		dst.Scores[target] = a - b
	case "*=":
		dst.Scores[target] = a * b
	case "/=":
		if b == 0 {
			return ErrInvalid
		}
		dst.Scores[target] = a / b
	case "%=":
		if b == 0 {
			return ErrInvalid
		}
		dst.Scores[target] = a % b
	case "<":
		if b < a {
			dst.Scores[target] = b
		}
	case ">":
		if b > a {
			dst.Scores[target] = b
		}
	case "><":
		dst.Scores[target], src.Scores[source] = b, a
	default:
		return ErrInvalid
	}
	m.bumpLocked()
	return nil
}
