package scoreboard

import "encoding/json"

func (m *Model) MarshalJSON() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	type model Model
	return json.Marshal((*model)(m))
}

func (m *Model) UnmarshalJSON(data []byte) error {
	type model Model
	var saved model
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Objectives = saved.Objectives
	m.Teams = saved.Teams
	m.Displays = saved.Displays
	m.BossBars = saved.BossBars
	m.TriggerEnabled = saved.TriggerEnabled
	m.ObjectiveTriggers = saved.ObjectiveTriggers
	if m.Objectives == nil {
		m.Objectives = map[string]*Objective{}
	}
	for k, o := range m.Objectives {
		if o == nil {
			delete(m.Objectives, k)
			continue
		}
		if o.Scores == nil {
			o.Scores = map[string]int{}
		}
	}
	if m.Teams == nil {
		m.Teams = map[string]*Team{}
	}
	for k, t := range m.Teams {
		if t == nil {
			delete(m.Teams, k)
			continue
		}
		if t.Members == nil {
			t.Members = map[string]bool{}
		}
	}
	if m.Displays == nil {
		m.Displays = map[string]string{}
	}
	if m.BossBars == nil {
		m.BossBars = map[string]*BossBar{}
	}
	for k, b := range m.BossBars {
		if b == nil {
			delete(m.BossBars, k)
		}
	}
	if m.TriggerEnabled == nil {
		m.TriggerEnabled = map[string]bool{}
	}
	if m.ObjectiveTriggers == nil {
		m.ObjectiveTriggers = map[string]map[string]bool{}
	}
	for k, tr := range m.ObjectiveTriggers {
		if tr == nil {
			m.ObjectiveTriggers[k] = map[string]bool{}
		}
	}
	m.bumpLocked()
	return nil
}
