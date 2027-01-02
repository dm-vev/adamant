package scoreboard

// SetTriggerEnabledFor enables or disables a specific trigger objective for entity.
func (m *Model) SetTriggerEnabledFor(objective, entity string, enabled bool) {
	if objective == "" || entity == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ObjectiveTriggers == nil {
		m.ObjectiveTriggers = map[string]map[string]bool{}
	}
	if enabled {
		if m.ObjectiveTriggers[objective] == nil {
			m.ObjectiveTriggers[objective] = map[string]bool{}
		}
		m.ObjectiveTriggers[objective][entity] = true
		return
	}
	if ents := m.ObjectiveTriggers[objective]; ents != nil {
		delete(ents, entity)
		if len(ents) == 0 {
			delete(m.ObjectiveTriggers, objective)
		}
	}
}

// TriggerIsEnabledFor reports whether objective's trigger is enabled for entity.
func (m *Model) TriggerIsEnabledFor(objective, entity string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.ObjectiveTriggers[objective][entity]
}

// SetTriggerEnabled is deprecated; triggers are scoped per objective via
// SetTriggerEnabledFor. Disabling clears entity from every objective.
func (m *Model) SetTriggerEnabled(entity string, enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if enabled {
		return
	}
	delete(m.TriggerEnabled, entity)
	for obj, ents := range m.ObjectiveTriggers {
		delete(ents, entity)
		if len(ents) == 0 {
			delete(m.ObjectiveTriggers, obj)
		}
	}
}

// TriggerIsEnabled reports whether entity has any per-objective trigger enabled.
func (m *Model) TriggerIsEnabled(entity string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, ents := range m.ObjectiveTriggers {
		if ents[entity] {
			return true
		}
	}
	return false
}

func (m *Model) TriggerUse(objective, entity string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.Objectives[objective]
	if o == nil {
		return ErrNotFound
	}
	if o.Criteria != Trigger {
		return ErrInvalid
	}
	if !m.ObjectiveTriggers[objective][entity] {
		return ErrInvalid
	}
	o.Scores[entity]++
	delete(m.ObjectiveTriggers[objective], entity)
	if len(m.ObjectiveTriggers[objective]) == 0 {
		delete(m.ObjectiveTriggers, objective)
	}
	m.bumpLocked()
	return nil
}
