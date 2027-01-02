package scoreboard

// Team contains team membership and display rules.
type Team struct {
	Name              string          `json:"name"`
	DisplayName       string          `json:"display_name"`
	Prefix            string          `json:"prefix"`
	Suffix            string          `json:"suffix"`
	Color             string          `json:"color"`
	FriendlyFire      bool            `json:"friendly_fire"`
	NameTagVisibility string          `json:"nametag_visibility"`
	Collision         string          `json:"collision"`
	Members           map[string]bool `json:"members"`
}

func (m *Model) AddTeam(name, display string) error {
	if name == "" || len(name) > 16 {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Teams[name] != nil {
		return ErrExists
	}
	m.Teams[name] = &Team{Name: name, DisplayName: display, Color: "white", FriendlyFire: true, NameTagVisibility: "always", Collision: "always", Members: map[string]bool{}}
	return nil
}

func (m *Model) RemoveTeam(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Teams[name] == nil {
		return false
	}
	delete(m.Teams, name)
	return true
}

func (m *Model) JoinTeam(team string, members ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.Teams[team]
	if t == nil {
		return ErrNotFound
	}
	for _, mbr := range members {
		for _, other := range m.Teams {
			delete(other.Members, mbr)
		}
		t.Members[mbr] = true
	}
	return nil
}

func (m *Model) LeaveTeam(members ...string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, t := range m.Teams {
		for _, mbr := range members {
			if t.Members[mbr] {
				delete(t.Members, mbr)
				n++
			}
		}
	}
	return n
}

func (m *Model) TeamFor(member string) (Team, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, t := range m.Teams {
		if t.Members[member] {
			c := *t
			c.Members = make(map[string]bool, len(t.Members))
			for k, v := range t.Members {
				c.Members[k] = v
			}
			return c, true
		}
	}
	return Team{}, false
}

// ModifyTeam updates one of the team display and interaction rules.
func (m *Model) ModifyTeam(name, property, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	team := m.Teams[name]
	if team == nil {
		return ErrNotFound
	}
	switch property {
	case "displayName":
		team.DisplayName = value
	case "prefix":
		team.Prefix = value
	case "suffix":
		team.Suffix = value
	case "color":
		switch value {
		case "black", "dark_blue", "dark_green", "dark_aqua", "dark_red", "dark_purple", "gold", "gray", "dark_gray", "blue", "green", "aqua", "red", "light_purple", "yellow", "white", "reset":
			team.Color = value
		default:
			return ErrInvalid
		}
	case "friendlyFire":
		switch value {
		case "true":
			team.FriendlyFire = true
		case "false":
			team.FriendlyFire = false
		default:
			return ErrInvalid
		}
	case "nametagVisibility":
		switch value {
		case "always", "never", "hideForOtherTeams", "hideForOwnTeam":
			team.NameTagVisibility = value
		default:
			return ErrInvalid
		}
	case "collisionRule":
		switch value {
		case "always", "never", "pushOtherTeams", "pushOwnTeam":
			team.Collision = value
		default:
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

// Team returns a copy of a named team.
func (m *Model) Team(name string) (Team, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	team := m.Teams[name]
	if team == nil {
		return Team{}, false
	}
	copy := *team
	copy.Members = make(map[string]bool, len(team.Members))
	for member, present := range team.Members {
		copy.Members[member] = present
	}
	return copy, true
}
