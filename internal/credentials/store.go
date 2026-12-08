package credentials

// allow: SIZE_OK — the shared credential state machine keeps persisted records and in-memory authorization indexes under one lock.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	credentialFileName = "shared-credentials.json"
	placeholderPrefix  = "omo-webchat-placeholder-"
)

var (
	ErrInvalid      = errors.New("credentials: invalid value")
	ErrNotFound     = errors.New("credentials: provider not found")
	ErrUnauthorized = errors.New("credentials: unauthorized")
	ErrForbidden    = errors.New("credentials: audience access denied")
	ErrPersistence  = errors.New("credentials: persistence failed")
)

type credentialFile struct {
	Version   int                   `json:"version"`
	Providers map[ProviderID]record `json:"providers"`
}

type record struct {
	APIKey     string            `json:"apiKey"`
	BaseURL    string            `json:"baseUrl"`
	AuthHeader string            `json:"authHeader"`
	Audience   Audience          `json:"audience"`
	Usage      map[string]uint64 `json:"usage"`
}

type placeholderOwner struct {
	userID   string
	provider ProviderID
}

type Store struct {
	stateDir   string
	identities IdentityReader

	mu           sync.Mutex
	providers    map[ProviderID]record
	placeholders map[PlaceholderToken]placeholderOwner
	byOwner      map[placeholderOwner]PlaceholderToken
}

// Open loads the typed credential store from stateDir, creating the directory
// with private permissions when needed.
func Open(stateDir string, identities IdentityReader) (*Store, error) {
	if stateDir == "" || identities == nil {
		return nil, ErrInvalid
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create credential state directory: %w", err)
	}
	store := &Store{
		stateDir: stateDir, identities: identities, providers: map[ProviderID]record{},
		placeholders: map[PlaceholderToken]placeholderOwner{}, byOwner: map[placeholderOwner]PlaceholderToken{},
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, credentialFileName))
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read credential state", ErrPersistence)
	}
	var file credentialFile
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("%w: decode credential state", ErrPersistence)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing credential state", ErrPersistence)
	}
	if file.Version != 1 || file.Providers == nil {
		return nil, fmt.Errorf("%w: unsupported credential state", ErrPersistence)
	}
	for provider, value := range file.Providers {
		credential := Credential{
			Provider: provider, APIKey: value.APIKey, BaseURL: value.BaseURL,
			AuthHeader: value.AuthHeader, Audience: value.Audience,
		}
		if err := credential.validate(); err != nil {
			return nil, fmt.Errorf("%w: invalid stored credential", ErrPersistence)
		}
		if value.Usage == nil {
			value.Usage = map[string]uint64{}
		}
		store.providers[provider] = value
	}
	return store, nil
}

// Set atomically saves a shared provider credential. API keys never appear in
// ProviderView or any error returned by this package.
func (s *Store) Set(ctx context.Context, credential Credential) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("save provider credential: %w", err)
	}
	if err := credential.validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	candidate := cloneRecords(s.providers)
	candidate[credential.Provider] = record{
		APIKey: credential.APIKey, BaseURL: credential.BaseURL, AuthHeader: credential.AuthHeader,
		Audience: cloneAudience(credential.Audience), Usage: usageFor(candidate, credential.Provider),
	}
	if err := s.persist(candidate); err != nil {
		return err
	}
	s.providers = candidate
	return nil
}

// Delete removes one shared provider credential and revokes its in-memory
// placeholders after the deletion is durably saved.
func (s *Store) Delete(ctx context.Context, provider ProviderID) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("delete provider credential: %w", err)
	}
	if !validProvider(provider) {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("delete provider credential: %w", err)
	}
	if _, exists := s.providers[provider]; exists {
		candidate := cloneRecords(s.providers)
		delete(candidate, provider)
		if err := s.persist(candidate); err != nil {
			return err
		}
		s.providers = candidate
	}
	for token, owner := range s.placeholders {
		if owner.provider == provider {
			delete(s.placeholders, token)
			delete(s.byOwner, owner)
		}
	}
	return nil
}

// PublicView returns the current eligible user's provider configuration and
// usage count without exposing its API key.
func (s *Store) PublicView(userID string, provider ProviderID) (ProviderView, error) {
	s.mu.Lock()
	value, ok := s.providers[provider]
	s.mu.Unlock()
	if !ok {
		return ProviderView{}, ErrNotFound
	}
	if err := s.checkAccess(userID, value.Audience); err != nil {
		return ProviderView{}, err
	}
	return ProviderView{
		Provider: provider, BaseURL: value.BaseURL, AuthHeader: value.AuthHeader,
		Audience: cloneAudience(value.Audience), Usage: value.Usage[userID],
	}, nil
}

// AdminView returns shared provider configuration and per-user usage without
// exposing the API key or any issued placeholder.
func (s *Store) AdminView(provider ProviderID) (AdminProviderView, error) {
	if !validProvider(provider) {
		return AdminProviderView{}, ErrInvalid
	}
	s.mu.Lock()
	value, ok := s.providers[provider]
	s.mu.Unlock()
	if !ok {
		return AdminProviderView{Provider: provider}, nil
	}
	return AdminProviderView{
		Provider: provider, Configured: true, BaseURL: value.BaseURL,
		Audience: cloneAudience(value.Audience), Usage: cloneUsage(value.Usage),
	}, nil
}

// IssuePlaceholder returns an in-memory, per-user/provider value that matches
// the reserved supervisor placeholder format.
func (s *Store) IssuePlaceholder(userID string, provider ProviderID) (PlaceholderToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.providers[provider]
	if !ok {
		return PlaceholderToken{}, ErrNotFound
	}
	if err := s.checkAccess(userID, value.Audience); err != nil {
		return PlaceholderToken{}, err
	}
	owner := placeholderOwner{userID: userID, provider: provider}
	if token, exists := s.byOwner[owner]; exists {
		return token, nil
	}
	var token PlaceholderToken
	for token.value == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return PlaceholderToken{}, fmt.Errorf("generate placeholder: %w", err)
		}
		candidate := PlaceholderToken{value: placeholderPrefix + hex.EncodeToString(raw)}
		if _, exists := s.placeholders[candidate]; !exists {
			token = candidate
		}
	}
	s.placeholders[token] = owner
	s.byOwner[owner] = token
	return token, nil
}

// RevokePlaceholder removes the user's in-memory token for one provider.
func (s *Store) RevokePlaceholder(userID string, provider ProviderID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner := placeholderOwner{userID: userID, provider: provider}
	if token, exists := s.byOwner[owner]; exists {
		delete(s.placeholders, token)
		delete(s.byOwner, owner)
	}
	return nil
}

type authorizeRequest struct {
	Provider ProviderID
	Token    PlaceholderToken
}

func (s *Store) authorize(ctx context.Context, request authorizeRequest) (record, error) {
	if err := ctx.Err(); err != nil {
		return record{}, fmt.Errorf("authorize provider request: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	owner, ok := s.placeholders[request.Token]
	if !ok || owner.provider != request.Provider || request.Token.value == "" {
		return record{}, ErrUnauthorized
	}
	value, ok := s.providers[request.Provider]
	if !ok {
		return record{}, ErrUnauthorized
	}
	if err := s.checkAccess(owner.userID, value.Audience); err != nil {
		return record{}, err
	}
	candidate := cloneRecords(s.providers)
	value = candidate[request.Provider]
	value.Usage[owner.userID]++
	candidate[request.Provider] = value
	if err := s.persist(candidate); err != nil {
		return record{}, err
	}
	s.providers = candidate
	return value, nil
}

func (s *Store) checkAccess(userID string, audience Audience) error {
	user, ok := s.identities.User(userID)
	account, accountOK := s.identities.Account(userID)
	if !ok || user.Disabled || !accountOK || account.Deleted || account.Locked || !account.Provisioned {
		return ErrUnauthorized
	}
	if audience.All {
		return nil
	}
	for _, teamID := range audience.TeamIDs {
		team, exists := s.identities.Team(teamID)
		if exists && (team.OwnerID == userID || hasTeamMember(team, userID)) {
			return nil
		}
	}
	return ErrForbidden
}
