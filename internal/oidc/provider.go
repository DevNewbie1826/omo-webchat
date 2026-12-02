// Package oidc is the OpenID Connect relying party: background provider
// discovery, the authorization redirect with PKCE and nonce, and the code
// exchange whose ID token is verified by go-oidc plus the checks it leaves to
// the caller (nonce, azp, subject).
package oidc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

var (
	ErrUnavailable  = errors.New("oidc: identity provider unavailable")
	ErrExchange     = errors.New("oidc: authorization code exchange failed")
	ErrInvalidToken = errors.New("oidc: invalid id token")
)

const (
	httpTimeout     = 10 * time.Second
	firstRetry      = time.Second
	maxRetry        = 30 * time.Second
	maxSubjectBytes = 255
)

// Clock lets tests drive token expiry and the discovery retry schedule; zero
// fields fall back to time.Now and time.After.
type Clock struct {
	Now   func() time.Time
	After func(time.Duration) <-chan time.Time
}

type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
	Logger       *slog.Logger
	Clock        Clock
}

type Claims struct {
	Subject       string
	Email         string
	EmailVerified bool
	DisplayName   string
}

type discovery struct {
	oauth      oauth2.Config
	verifier   *gooidc.IDTokenVerifier
	endSession string
}

type RelyingParty struct {
	cfg        Config
	client     *http.Client
	ready      chan struct{}
	discovered atomic.Pointer[discovery]
}

func New(cfg Config) *RelyingParty {
	if cfg.Clock.Now == nil {
		cfg.Clock.Now = time.Now
	}
	if cfg.Clock.After == nil {
		cfg.Clock.After = time.After
	}
	return &RelyingParty{cfg: cfg, client: &http.Client{Timeout: httpTimeout}, ready: make(chan struct{})}
}

func (rp *RelyingParty) Issuer() string { return rp.cfg.Issuer }

// Ready closes once discovery has succeeded.
func (rp *RelyingParty) Ready() <-chan struct{} { return rp.ready }

// Run discovers the provider, retrying with exponential backoff until it
// succeeds or ctx ends. Discovery happens once; later IdP outages surface as
// exchange failures, not as a return to the unavailable state.
func (rp *RelyingParty) Run(ctx context.Context) {
	delay := firstRetry
	for {
		err := rp.discover(ctx)
		if err == nil {
			rp.cfg.Logger.Info("oidc provider discovered", "issuer", rp.cfg.Issuer)
			return
		}
		rp.cfg.Logger.Warn("oidc discovery failed; retrying", "issuer", rp.cfg.Issuer, "retry_in", delay, "err", err)
		select {
		case <-ctx.Done():
			return
		case <-rp.cfg.Clock.After(delay):
		}
		delay = min(delay*2, maxRetry)
	}
}

func (rp *RelyingParty) discover(ctx context.Context) error {
	provider, err := gooidc.NewProvider(gooidc.ClientContext(ctx, rp.client), rp.cfg.Issuer)
	if err != nil {
		return err
	}
	var metadata struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return fmt.Errorf("decoding provider metadata: %w", err)
	}
	rp.discovered.Store(&discovery{
		oauth: oauth2.Config{
			ClientID: rp.cfg.ClientID, ClientSecret: rp.cfg.ClientSecret, Endpoint: provider.Endpoint(),
			RedirectURL: rp.cfg.RedirectURL, Scopes: rp.cfg.Scopes,
		},
		verifier:   provider.Verifier(&gooidc.Config{ClientID: rp.cfg.ClientID, Now: rp.cfg.Clock.Now}),
		endSession: metadata.EndSession,
	})
	close(rp.ready)
	return nil
}

// AuthCodeURL is the authorization redirect for one login: the nonce is bound
// into the ID token and the verifier's S256 challenge into the code.
func (rp *RelyingParty) AuthCodeURL(txn Txn) (string, error) {
	d := rp.discovered.Load()
	if d == nil {
		return "", ErrUnavailable
	}
	return d.oauth.AuthCodeURL(txn.State, gooidc.Nonce(txn.Nonce), oauth2.S256ChallengeOption(txn.Verifier)), nil
}

// Authenticate exchanges code with the transaction's PKCE verifier and
// returns the verified claims. go-oidc checks the signature, iss, aud and
// exp; it does not check the nonce or azp, so both are enforced here
// (OIDC Core 3.1.3.7).
func (rp *RelyingParty) Authenticate(ctx context.Context, code string, txn Txn) (Claims, error) {
	d := rp.discovered.Load()
	if d == nil {
		return Claims{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	token, err := d.oauth.Exchange(context.WithValue(ctx, oauth2.HTTPClient, rp.client), code, oauth2.VerifierOption(txn.Verifier))
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %w", ErrExchange, err)
	}
	rawIDToken, _ := token.Extra("id_token").(string)
	if rawIDToken == "" {
		return Claims{}, fmt.Errorf("%w: token response has no id_token", ErrInvalidToken)
	}
	idToken, err := d.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	var extra struct {
		AuthorizedParty   string       `json:"azp"`
		Email             string       `json:"email"`
		EmailVerified     flexibleBool `json:"email_verified"`
		Name              string       `json:"name"`
		PreferredUsername string       `json:"preferred_username"`
	}
	if err := idToken.Claims(&extra); err != nil {
		return Claims{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	switch {
	case len(idToken.Audience) > 1 && extra.AuthorizedParty == "":
		return Claims{}, fmt.Errorf("%w: multiple audiences without azp", ErrInvalidToken)
	case extra.AuthorizedParty != "" && extra.AuthorizedParty != rp.cfg.ClientID:
		return Claims{}, fmt.Errorf("%w: azp names another client", ErrInvalidToken)
	case txn.Nonce == "" || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(txn.Nonce)) != 1:
		return Claims{}, fmt.Errorf("%w: nonce mismatch", ErrInvalidToken)
	case idToken.Subject == "" || len(idToken.Subject) > maxSubjectBytes:
		return Claims{}, fmt.Errorf("%w: subject empty or longer than %d bytes", ErrInvalidToken, maxSubjectBytes)
	}
	return Claims{
		Subject:       idToken.Subject,
		Email:         strings.ToLower(strings.TrimSpace(extra.Email)),
		EmailVerified: bool(extra.EmailVerified),
		DisplayName:   firstNonEmpty(extra.Name, extra.PreferredUsername, extra.Email, idToken.Subject),
	}, nil
}

// EndSessionURL is the RP-initiated logout URL when the provider advertises
// end_session_endpoint. id_token_hint is omitted: ID tokens are never kept.
func (rp *RelyingParty) EndSessionURL(postLogoutRedirect string) (string, bool) {
	d := rp.discovered.Load()
	if d == nil || d.endSession == "" {
		return "", false
	}
	u, err := url.Parse(d.endSession)
	if err != nil {
		return "", false
	}
	query := u.Query()
	query.Set("client_id", rp.cfg.ClientID)
	query.Set("post_logout_redirect_uri", postLogoutRedirect)
	u.RawQuery = query.Encode()
	return u.String(), true
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// flexibleBool accepts the boolean email_verified claim and the "true"/"false"
// strings some providers send instead.
type flexibleBool bool

func (b *flexibleBool) UnmarshalJSON(raw []byte) error {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	switch v := value.(type) {
	case bool:
		*b = flexibleBool(v)
	case string:
		*b = flexibleBool(strings.EqualFold(v, "true"))
	default:
		*b = false
	}
	return nil
}
