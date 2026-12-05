package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

const sharedProviderMetadataKey = "webchatManaged"

// SharedProvider describes a provider endpoint shared with one account.
type SharedProvider struct {
	ID      string
	BaseURL string
}

// SharedProviderResolver returns shared proxy endpoints available to a user.
type SharedProviderResolver func(userID string) []SharedProvider

// SetSharedProviderResolver configures the resolver before settings composition begins.
func (m *Manager) SetSharedProviderResolver(resolve SharedProviderResolver) {
	m.sharedProviderResolver = resolve
}

type managedProviderBaseURL struct {
	ProxyURL        string          `json:"proxyUrl"`
	HadBaseURL      bool            `json:"hadBaseUrl"`
	OriginalBaseURL json.RawMessage `json:"originalBaseUrl,omitempty"`
}

func composeSharedProviderModels(current, auth []byte, eligible []SharedProvider) ([]byte, error) {
	authProviders, err := rawObject(auth)
	if err != nil {
		return nil, errors.New("invalid auth.json")
	}
	for _, entry := range authProviders {
		if _, err := rawObject(entry); err != nil {
			return nil, errors.New("invalid auth.json provider entry")
		}
	}

	root, err := rawObject(current)
	if err != nil {
		return nil, errors.New("invalid models.json")
	}
	metadataRaw := root[sharedProviderMetadataKey]
	metadata, err := rawObject(metadataRaw)
	if err != nil {
		return nil, errors.New("invalid models.json managed metadata")
	}
	managedRaw := metadata["sharedProviderBaseUrls"]
	managed, err := rawObject(managedRaw)
	if err != nil {
		return nil, errors.New("invalid models.json managed provider metadata")
	}
	if len(eligible) == 0 && len(managed) == 0 {
		return current, nil
	}
	providersRaw, hasProviders := root["providers"]
	providers := make(map[string]json.RawMessage)
	if hasProviders {
		providers, err = rawObject(providersRaw)
		if err != nil {
			return nil, errors.New("invalid models.json providers")
		}
	}

	nextManaged := make(map[string]json.RawMessage, len(managed)+len(eligible))
	userEdited := make(map[string]bool)
	eligibleByID := make(map[string]SharedProvider, len(eligible))
	for _, provider := range eligible {
		parsedURL, err := url.Parse(provider.BaseURL)
		if provider.ID == "" || err != nil ||
			(parsedURL.Scheme != "https" && parsedURL.Scheme != "http") || parsedURL.Host == "" {
			return nil, errors.New("invalid shared provider configuration")
		}
		eligibleByID[provider.ID] = provider
	}
	appliedOverlay := false
	for id, stateRaw := range managed {
		var state managedProviderBaseURL
		if err := json.Unmarshal(stateRaw, &state); err != nil || state.ProxyURL == "" {
			return nil, errors.New("invalid models.json managed provider metadata")
		}
		providerRaw, exists := providers[id]
		if !exists {
			continue
		}
		provider, err := rawObject(providerRaw)
		if err != nil {
			return nil, errors.New("invalid models.json provider")
		}
		baseURL, hasBaseURL, err := providerBaseURL(provider)
		if err != nil {
			return nil, errors.New("invalid models.json provider baseUrl")
		}
		if !hasBaseURL || baseURL != state.ProxyURL {
			userEdited[id] = true
			continue
		}
		if _, remainsEligible := eligibleByID[id]; remainsEligible {
			if _, personal := authProviders[id]; !personal && !hasProviderAPIKey(provider) {
				nextManaged[id] = stateRaw
				continue
			}
		}
		if state.HadBaseURL {
			provider["baseUrl"] = bytes.Clone(state.OriginalBaseURL)
		} else {
			delete(provider, "baseUrl")
		}
		encoded, err := rawObjectBytes(provider)
		if err != nil {
			return nil, fmt.Errorf("encode models.json provider: %w", err)
		}
		providers[id] = encoded
	}

	for _, shared := range eligible {
		if userEdited[shared.ID] {
			continue
		}
		if _, alreadyManaged := nextManaged[shared.ID]; alreadyManaged {
			provider, err := rawObject(providers[shared.ID])
			if err != nil {
				return nil, errors.New("invalid models.json provider")
			}
			provider["baseUrl"], err = json.Marshal(shared.BaseURL)
			if err != nil {
				return nil, fmt.Errorf("encode shared provider baseUrl: %w", err)
			}
			providers[shared.ID], err = rawObjectBytes(provider)
			if err != nil {
				return nil, fmt.Errorf("encode models.json provider: %w", err)
			}
			var prior managedProviderBaseURL
			if err := json.Unmarshal(nextManaged[shared.ID], &prior); err != nil {
				return nil, errors.New("invalid models.json managed provider metadata")
			}
			prior.ProxyURL = shared.BaseURL
			state, err := json.Marshal(prior)
			if err != nil {
				return nil, fmt.Errorf("encode managed provider metadata: %w", err)
			}
			nextManaged[shared.ID] = state
			appliedOverlay = true
			continue
		}
		if _, personal := authProviders[shared.ID]; personal {
			continue
		}
		provider, exists := providers[shared.ID]
		providerFields := make(map[string]json.RawMessage)
		if exists {
			providerFields, err = rawObject(provider)
			if err != nil {
				return nil, errors.New("invalid models.json provider")
			}
		}
		if hasProviderAPIKey(providerFields) {
			continue
		}
		state := managedProviderBaseURL{ProxyURL: shared.BaseURL}
		if _, ok, parseErr := providerBaseURL(providerFields); parseErr != nil {
			return nil, errors.New("invalid models.json provider baseUrl")
		} else if ok {
			state.HadBaseURL = true
			state.OriginalBaseURL = bytes.Clone(providerFields["baseUrl"])
		}
		providerFields["baseUrl"], err = json.Marshal(shared.BaseURL)
		if err != nil {
			return nil, fmt.Errorf("encode shared provider baseUrl: %w", err)
		}
		providers[shared.ID], err = rawObjectBytes(providerFields)
		if err != nil {
			return nil, fmt.Errorf("encode models.json provider: %w", err)
		}
		encodedState, err := json.Marshal(state)
		if err != nil {
			return nil, fmt.Errorf("encode managed provider metadata: %w", err)
		}
		nextManaged[shared.ID] = encodedState
		appliedOverlay = true
	}

	if len(managed) == 0 && !appliedOverlay {
		return current, nil
	}
	if len(nextManaged) == 0 {
		delete(metadata, "sharedProviderBaseUrls")
	} else {
		metadata["sharedProviderBaseUrls"], err = rawObjectBytes(nextManaged)
		if err != nil {
			return nil, fmt.Errorf("encode managed provider metadata: %w", err)
		}
	}
	if len(metadata) == 0 {
		delete(root, sharedProviderMetadataKey)
	} else {
		root[sharedProviderMetadataKey], err = rawObjectBytes(metadata)
		if err != nil {
			return nil, fmt.Errorf("encode models.json managed metadata: %w", err)
		}
	}
	root["providers"], err = rawObjectBytes(providers)
	if err != nil {
		return nil, fmt.Errorf("encode models.json providers: %w", err)
	}
	result, err := rawObjectBytes(root)
	if err != nil {
		return nil, fmt.Errorf("encode models.json: %w", err)
	}
	return result, nil
}

func providerBaseURL(provider map[string]json.RawMessage) (string, bool, error) {
	raw, exists := provider["baseUrl"]
	if !exists {
		return "", false, nil
	}
	var baseURL string
	if err := json.Unmarshal(raw, &baseURL); err != nil {
		return "", true, err
	}
	return baseURL, true, nil
}

func hasProviderAPIKey(provider map[string]json.RawMessage) bool {
	_, exists := provider["apiKey"]
	return exists
}
