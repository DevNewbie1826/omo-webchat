package accounts

import (
	"encoding/json"
	"fmt"
	"slices"
)

func composeManagedPackage(current []byte, packageSpec string, enabled bool) ([]byte, error) {
	top, err := rawObject(current)
	if err != nil {
		return nil, err
	}
	managed, err := rawObject(top["webchatManaged"])
	if err != nil {
		return nil, fmt.Errorf("decode webchatManaged: %w", err)
	}
	oldPackages, err := rawStrings(managed["packages"])
	if err != nil {
		return nil, fmt.Errorf("decode managed packages: %w", err)
	}
	packages, err := preservedArray(top["packages"], oldPackages)
	if err != nil {
		return nil, fmt.Errorf("preserve packages: %w", err)
	}
	nextManaged := slices.Clone(oldPackages)
	if enabled {
		var authored []string
		if err := json.Unmarshal(top["packages"], &authored); err != nil && len(top["packages"]) > 0 {
			return nil, err
		}
		if !slices.Contains(authored, packageSpec) && !slices.Contains(nextManaged, packageSpec) {
			nextManaged = append(nextManaged, packageSpec)
		}
	} else {
		nextManaged = slices.DeleteFunc(nextManaged, func(value string) bool { return value == packageSpec })
	}
	encodedPackages, err := encodeStrings(nextManaged)
	if err != nil {
		return nil, fmt.Errorf("encode managed packages: %w", err)
	}
	top["packages"] = rawStringArray(append(packages, encodedPackages...))
	managedPackages, err := encodeStringArray(nextManaged)
	if err != nil {
		return nil, fmt.Errorf("encode managed package paths: %w", err)
	}
	managed["packages"] = managedPackages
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
