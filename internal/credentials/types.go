package credentials

import (
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type ProviderID string

// PlaceholderToken is a proxy credential. Formatting it never reveals its
// value; Value is only for passing it to the engine environment.
type PlaceholderToken struct {
	value string
}

func (token PlaceholderToken) Value() string { return token.value }
func (PlaceholderToken) String() string      { return "[redacted]" }

type Audience struct {
	All     bool     `json:"all"`
	TeamIDs []string `json:"teamIds,omitempty"`
}

type Credential struct {
	Provider   ProviderID `json:"provider"`
	APIKey     string     `json:"apiKey"`
	BaseURL    string     `json:"baseUrl"`
	AuthHeader string     `json:"authHeader"`
	Audience   Audience   `json:"audience"`
}

type ProviderView struct {
	Provider   ProviderID `json:"provider"`
	BaseURL    string     `json:"baseUrl"`
	AuthHeader string     `json:"authHeader"`
	Audience   Audience   `json:"audience"`
	Usage      uint64     `json:"usage"`
}

type AdminProviderView struct {
	Provider   ProviderID        `json:"provider"`
	Configured bool              `json:"configured"`
	BaseURL    string            `json:"baseUrl,omitempty"`
	Audience   Audience          `json:"audience,omitempty"`
	Usage      map[string]uint64 `json:"usage,omitempty"`
}

// IdentityReader supplies live account and team state for every authorization.
type IdentityReader interface {
	User(string) (identity.User, bool)
	Account(string) (identity.Account, bool)
	Team(string) (identity.Team, bool)
}

// NewCredential derives the only supported upstream auth header for a provider.
func NewCredential(provider ProviderID, apiKey, baseURL string, audience Audience) (Credential, error) {
	header, ok := providerAuthHeader(provider)
	if !ok {
		return Credential{}, ErrInvalid
	}
	credential := Credential{
		Provider: provider, APIKey: apiKey, BaseURL: baseURL,
		AuthHeader: header, Audience: cloneAudience(audience),
	}
	if err := credential.validate(); err != nil {
		return Credential{}, err
	}
	return credential, nil
}

func (c Credential) validate() error {
	if !validProvider(c.Provider) || c.APIKey == "" ||
		strings.ContainsAny(c.APIKey, " \t\r\n") ||
		!authHeaderForProvider(c.Provider, c.AuthHeader) ||
		!validBaseURL(c.BaseURL) || !validAudience(c.Audience) {
		return ErrInvalid
	}
	return nil
}

func validProvider(provider ProviderID) bool {
	_, ok := providerAuthHeader(provider)
	return ok
}

func authHeaderForProvider(provider ProviderID, header string) bool {
	expected, ok := providerAuthHeader(provider)
	return ok && header == expected
}

func providerAuthHeader(provider ProviderID) (string, bool) {
	switch provider {
	case "anthropic":
		return "x-api-key", true
	case "openai", "openrouter":
		return "Authorization", true
	case "google":
		return "x-goog-api-key", true
	default:
		return "", false
	}
}

func validBaseURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || !parsed.IsAbs() || parsed.Opaque != "" ||
		parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		strings.ContainsAny(parsed.Host, "\r\n\\") || strings.Contains(parsed.EscapedPath(), "//") ||
		(parsed.Path != "" && !safePath(parsed.Path)) ||
		(parsed.Scheme == "http" && !isLoopbackHost(parsed.Hostname())) {
		return false
	}
	return true
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validAudience(audience Audience) bool {
	if audience.All {
		return len(audience.TeamIDs) == 0
	}
	if len(audience.TeamIDs) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(audience.TeamIDs))
	for _, teamID := range audience.TeamIDs {
		if teamID == "" || strings.TrimSpace(teamID) != teamID {
			return false
		}
		if _, exists := seen[teamID]; exists {
			return false
		}
		seen[teamID] = struct{}{}
	}
	return true
}

func cloneAudience(audience Audience) Audience {
	return Audience{All: audience.All, TeamIDs: slices.Clone(audience.TeamIDs)}
}

func hasTeamMember(team identity.Team, userID string) bool {
	_, ok := team.Members[userID]
	return ok
}
