package accounts

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSettingsComposerPreservesUserJSONAndLayersResources(t *testing.T) {
	current := []byte(`{"custom" : { "untouched" : [1,  2] },"skills":[ { "local" : true } ],"extensions":["user-extension"]}`)
	resources := []ManagedResource{
		{Name: "shared", Path: "/state/resources/global/skills/shared", Kind: "skills", Scope: ScopeGlobal, Enabled: true},
		{Name: "shared", Path: "/state/resources/teams/t-z/skills/shared", Kind: "skills", Scope: ScopeTeam, TeamName: "Zulu", Enabled: true},
		{Name: "shared", Path: "/home/u/.omo/agent/skills/shared", Kind: "skills", Scope: ScopeUser, Enabled: true},
		{Name: "alpha", Path: "/state/resources/teams/t-a/extensions/alpha", Kind: "extensions", Scope: ScopeTeam, TeamName: "Alpha", Enabled: true},
		{Name: "beta", Path: "/state/resources/teams/t-b/extensions/beta", Kind: "extensions", Scope: ScopeTeam, TeamName: "Beta", Enabled: true},
		{Name: "plugin", Path: "/state/resources/global/extensions/plugin", Kind: "extensions", Scope: ScopeGlobal, Enabled: true},
		{Name: "plugin", Path: "/state/resources/teams/t-a/extensions/plugin", Kind: "extensions", Scope: ScopeTeam, TeamName: "Alpha", Enabled: true},
		{Name: "plugin", Path: "/home/u/.omo/agent/extensions/plugin", Kind: "extensions", Scope: ScopeUser, Enabled: true},
	}

	got, err := composeSettings(current, resources)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{ "untouched" : [1,  2] }`,
		`{ "local" : true }`,
		`"user-extension"`,
		`"/state/resources/teams/t-z/skills"`,
		`"/state/resources/global/skills"`,
		`"/state/resources/teams/t-a/extensions/alpha"`,
		`"/state/resources/teams/t-b/extensions/beta"`,
		`"/home/u/.omo/agent/extensions/plugin"`,
	} {
		if !strings.Contains(string(got), raw) {
			t.Fatalf("composed settings lost byte-preserved or ordered entry %q: %s", raw, got)
		}
	}

	var composed struct {
		Skills         []json.RawMessage `json:"skills"`
		Extensions     []string          `json:"extensions"`
		WebchatManaged struct {
			Skills []string `json:"skills"`
		} `json:"webchatManaged"`
	}
	if err := json.Unmarshal(got, &composed); err != nil {
		t.Fatal(err)
	}
	if len(composed.Skills) != 3 ||
		string(composed.Skills[1]) != `"/state/resources/teams/t-z/skills"` ||
		string(composed.Skills[2]) != `"/state/resources/global/skills"` {
		t.Fatalf("shared skill search roots = %v", composed.Skills)
	}
	if len(composed.WebchatManaged.Skills) != 2 ||
		composed.WebchatManaged.Skills[0] != "/state/resources/teams/t-z/skills" ||
		composed.WebchatManaged.Skills[1] != "/state/resources/global/skills" {
		t.Fatalf("managed skill search roots = %v", composed.WebchatManaged.Skills)
	}
	if len(composed.Extensions) != 4 || composed.Extensions[0] != "user-extension" ||
		composed.Extensions[1] != "/home/u/.omo/agent/extensions/plugin" ||
		composed.Extensions[2] != "/state/resources/teams/t-a/extensions/alpha" ||
		composed.Extensions[3] != "/state/resources/teams/t-b/extensions/beta" {
		t.Fatalf("team extension order = %v", composed.Extensions)
	}
}

func TestSettingsComposerRemovesDepartedTeamAndWritesDisabledExclusion(t *testing.T) {
	current := []byte(`{"skills":["/state/resources/teams/old/skills/retired","/home/u/.omo/agent/skills/local"],"webchatManaged":{"skills":["/state/resources/teams/old/skills/retired"]}}`)
	resources := []ManagedResource{
		{Name: "global-only", Path: "/state/resources/global/skills/global-only", Kind: "skills", Scope: ScopeGlobal, Enabled: false},
	}

	got, err := composeSettings(current, resources)
	if err != nil {
		t.Fatal(err)
	}
	var composed struct {
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal(got, &composed); err != nil {
		t.Fatal(err)
	}
	if len(composed.Skills) != 3 ||
		composed.Skills[0] != "/home/u/.omo/agent/skills/local" ||
		composed.Skills[1] != "/state/resources/global/skills" ||
		composed.Skills[2] != "-/state/resources/global/skills/global-only" {
		t.Fatalf("recomposed skills = %v", composed.Skills)
	}
	if strings.Contains(string(got), "/state/resources/teams/old/skills/retired") {
		t.Fatalf("departed team's entry remained managed: %s", got)
	}
}

func TestSettingsComposerOwnsOnlyManagedNPMEntries(t *testing.T) {
	current := []byte(`{"packages":["npm:authored","npm:old"],"webchatManaged":{"packages":["npm:old"],"other":{"kept":true}}}`)
	added, err := composeManagedPackage(current, "npm:new-package@1.2.3", true)
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Packages []string `json:"packages"`
		Managed  struct {
			Packages []string        `json:"packages"`
			Other    json.RawMessage `json:"other"`
		} `json:"webchatManaged"`
	}
	if err := json.Unmarshal(added, &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Packages) != 3 || settings.Packages[0] != "npm:authored" ||
		settings.Packages[1] != "npm:old" || settings.Packages[2] != "npm:new-package@1.2.3" {
		t.Fatalf("package list after install = %v", settings.Packages)
	}
	if len(settings.Managed.Packages) != 2 || settings.Managed.Packages[0] != "npm:old" ||
		settings.Managed.Packages[1] != "npm:new-package@1.2.3" || string(settings.Managed.Other) != `{"kept":true}` {
		t.Fatalf("managed package state = %+v", settings.Managed)
	}

	removed, err := composeManagedPackage(added, "npm:new-package@1.2.3", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(removed, &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Packages) != 2 || settings.Packages[0] != "npm:authored" ||
		settings.Packages[1] != "npm:old" || len(settings.Managed.Packages) != 1 ||
		settings.Managed.Packages[0] != "npm:old" {
		t.Fatalf("package list after removal = %+v", settings)
	}
}
