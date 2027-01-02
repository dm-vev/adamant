package archtest

import "testing"

// TestHostileVillagerLayers keeps villagers independent of other families'
// private state and prevents hostiles from reaching into villager internals.
// TestEntityLayers only enforces the core boundary.
func TestHostileVillagerLayers(t *testing.T) {
	groups, err := readEntityGroups(entityGroups)
	if err != nil {
		t.Fatal(err)
	}
	uses, _, err := entityLayerUses(groups)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range uses {
		if u.exported {
			continue
		}
		villagerUsesFamily := u.user == "villager" && u.home != coreGroup && u.home != aiGroup
		hostileUsesVillager := u.user == "hostile" && u.home == "villager"
		if villagerUsesFamily || hostileUsesVillager {
			t.Errorf("server/entity/%s (%s) uses %s from %s", u.file, u.user, u.name, u.home)
		}
	}
}
