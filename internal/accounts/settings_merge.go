package accounts

import (
	"fmt"
	"path/filepath"
	"sort"
)

type ResourceScope string

const (
	ScopeUser   ResourceScope = "user"
	ScopeTeam   ResourceScope = "team"
	ScopeGlobal ResourceScope = "global"
)

type ManagedResource struct {
	Name     string
	Path     string
	Kind     string
	Scope    ResourceScope
	TeamName string
	Enabled  bool
}

func composeSettings(current []byte, resources []ManagedResource) ([]byte, error) {
	top, err := rawObject(current)
	if err != nil {
		return nil, err
	}
	managed, err := rawObject(top["webchatManaged"])
	if err != nil {
		return nil, fmt.Errorf("decode webchatManaged: %w", err)
	}
	oldSkills, err := rawStrings(managed["skills"])
	if err != nil {
		return nil, fmt.Errorf("decode managed skills: %w", err)
	}
	oldExtensions, err := rawStrings(managed["extensions"])
	if err != nil {
		return nil, fmt.Errorf("decode managed extensions: %w", err)
	}
	skills, err := preservedArray(top["skills"], oldSkills)
	if err != nil {
		return nil, fmt.Errorf("preserve skills: %w", err)
	}
	extensions, err := preservedArray(top["extensions"], oldExtensions)
	if err != nil {
		return nil, fmt.Errorf("preserve extensions: %w", err)
	}
	ordered := append([]ManagedResource(nil), resources...)
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := scopeOrder(ordered[i].Scope), scopeOrder(ordered[j].Scope)
		if left != right {
			return left < right
		}
		if ordered[i].TeamName != ordered[j].TeamName {
			return ordered[i].TeamName < ordered[j].TeamName
		}
		return ordered[i].Name < ordered[j].Name
	})
	extensionNames := make(map[string]struct{})
	newSkills := skillSettingsPaths(ordered)
	newExtensions := make([]string, 0)
	for _, resource := range ordered {
		switch resource.Kind {
		case "skills":
			continue
		case "extensions":
			if _, exists := extensionNames[resource.Name]; exists {
				continue
			}
			extensionNames[resource.Name] = struct{}{}
			newExtensions = append(newExtensions, managedPath(resource))
		default:
			return nil, fmt.Errorf("unknown managed resource kind %q", resource.Kind)
		}
	}
	encodedSkills, err := encodeStrings(newSkills)
	if err != nil {
		return nil, fmt.Errorf("encode managed skills: %w", err)
	}
	encodedExtensions, err := encodeStrings(newExtensions)
	if err != nil {
		return nil, fmt.Errorf("encode managed extensions: %w", err)
	}
	top["skills"] = rawStringArray(append(skills, encodedSkills...))
	top["extensions"] = rawStringArray(append(extensions, encodedExtensions...))
	managedSkills, err := encodeStringArray(newSkills)
	if err != nil {
		return nil, fmt.Errorf("encode managed skill paths: %w", err)
	}
	managedExtensions, err := encodeStringArray(resourcePaths(ordered, "extensions"))
	if err != nil {
		return nil, fmt.Errorf("encode managed extension paths: %w", err)
	}
	managed["skills"] = managedSkills
	managed["extensions"] = managedExtensions
	top["webchatManaged"], err = rawObjectBytes(managed)
	if err != nil {
		return nil, fmt.Errorf("encode webchatManaged: %w", err)
	}
	composed, err := rawObjectBytes(top)
	if err != nil {
		return nil, fmt.Errorf("encode settings: %w", err)
	}
	return composed, nil
}

func scopeOrder(scope ResourceScope) int {
	switch scope {
	case ScopeUser:
		return 0
	case ScopeTeam:
		return 1
	case ScopeGlobal:
		return 2
	default:
		return 3
	}
}

func managedPath(resource ManagedResource) string {
	if resource.Enabled {
		return resource.Path
	}
	return "-" + resource.Path
}

func skillSettingsPaths(resources []ManagedResource) []string {
	paths := make([]string, 0)
	roots := make(map[string]struct{})
	for _, resource := range resources {
		if resource.Kind != "skills" {
			continue
		}
		switch resource.Scope {
		case ScopeUser:
			if !resource.Enabled {
				paths = append(paths, managedPath(resource))
			}
		case ScopeTeam, ScopeGlobal:
			root := filepath.Dir(resource.Path)
			if _, exists := roots[root]; !exists {
				roots[root] = struct{}{}
				paths = append(paths, root)
			}
			if !resource.Enabled {
				paths = append(paths, managedPath(resource))
			}
		}
	}
	return paths
}

func resourcePaths(resources []ManagedResource, kind string) []string {
	paths := make([]string, 0)
	for _, resource := range resources {
		if resource.Kind == kind {
			paths = append(paths, resource.Path)
		}
	}
	return paths
}
