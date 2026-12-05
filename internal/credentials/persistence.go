package credentials

import (
	"fmt"
	"path/filepath"

	"github.com/DevNewbie1826/omo-webchat/internal/atomicfile"
)

func (s *Store) persist(providers map[ProviderID]record) error {
	raw := credentialFile{Version: 1, Providers: providers}
	if err := atomicfile.WriteJSON(filepath.Join(s.stateDir, credentialFileName), raw, 0o600); err != nil {
		return fmt.Errorf("%w: install credential state", ErrPersistence)
	}
	return nil
}

func usageFor(providers map[ProviderID]record, provider ProviderID) map[string]uint64 {
	if value, ok := providers[provider]; ok && value.Usage != nil {
		return cloneUsage(value.Usage)
	}
	return map[string]uint64{}
}

func cloneUsage(source map[string]uint64) map[string]uint64 {
	result := make(map[string]uint64, len(source))
	for userID, count := range source {
		result[userID] = count
	}
	return result
}

func cloneRecords(source map[ProviderID]record) map[ProviderID]record {
	result := make(map[ProviderID]record, len(source))
	for provider, value := range source {
		value.Audience = cloneAudience(value.Audience)
		value.Usage = cloneUsage(value.Usage)
		result[provider] = value
	}
	return result
}
