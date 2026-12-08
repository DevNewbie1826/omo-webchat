// Package auth implements password login, user-bound session tokens, request
// principals, and brute-force protection.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"
)

const (
	// CookieName is the session cookie name when the public URL is not https.
	CookieName = "th_session"
	// SecureCookieName is the session cookie name behind an https public URL:
	// the __Host- prefix makes browsers require Secure, Path=/ and no Domain.
	SecureCookieName = "__Host-th_session"
	// SessionTTL is the sliding lifetime of a session token.
	SessionTTL = 24 * time.Hour
	// SessionAbsoluteCap is the lifetime ceiling of a session token in sso-dev
	// and multi-user modes: activity renews the sliding TTL but never extends a
	// token past this age. Password-only mode keeps the sliding-only lifetime.
	SessionAbsoluteCap = 30 * 24 * time.Hour

	tokenBytes  = 32
	maxFailures = 10
	// failureWindow is the fixed period, starting with the first failure, in
	// which ten failures trigger a ban. A ban then lasts for banDuration.
	failureWindow = time.Hour
	banDuration   = time.Hour
	cleanupEvery  = 10 * time.Minute
)

type session struct {
	userID    string
	createdAt time.Time
	expiresAt time.Time
}

type failureRecord struct {
	count          int
	countExpiresAt time.Time
	bannedUntil    time.Time
}

// Option configures a SessionStore.
type Option func(*storeOptions)

type storeOptions struct {
	absoluteCap time.Duration
}

// WithAbsoluteCap limits every token to at most d after creation, even while it
// is actively used. sso-dev and multi-user modes pass SessionAbsoluteCap;
// password-only mode passes nothing and keeps the sliding-only lifetime.
func WithAbsoluteCap(d time.Duration) Option {
	return func(o *storeOptions) {
		o.absoluteCap = d
	}
}

// SessionStore issues and validates session tokens bound to a user, and tracks
// login failures per IP.
type SessionStore struct {
	passwordHash [sha256.Size]byte
	// passwordSet is false in SSO deployments started without --password:
	// the hash of "" would otherwise accept an empty submission.
	passwordSet bool
	logger      *slog.Logger
	now         func() time.Time
	absoluteCap time.Duration

	mu       sync.Mutex
	sessions map[string]session
	byUser   map[string]map[string]struct{}
	failures map[string]*failureRecord
	onRevoke []func(tokens []string, userID string)
}

// NewSessionStore creates a store for the given access password and starts a
// janitor goroutine that stops when ctx is cancelled.
func NewSessionStore(ctx context.Context, password string, logger *slog.Logger, opts ...Option) *SessionStore {
	return newSessionStore(ctx, password, logger, time.Now, opts...)
}

func newSessionStore(ctx context.Context, password string, logger *slog.Logger, now func() time.Time, opts ...Option) *SessionStore {
	var options storeOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	s := &SessionStore{
		passwordHash: sha256.Sum256([]byte(password)),
		passwordSet:  password != "",
		logger:       logger,
		now:          now,
		absoluteCap:  options.absoluteCap,
		sessions:     make(map[string]session),
		byUser:       make(map[string]map[string]struct{}),
		failures:     make(map[string]*failureRecord),
	}
	go s.janitor(ctx)
	return s
}

// Create issues a new random token bound to userID and valid for SessionTTL.
func (s *SessionStore) Create(ctx context.Context, userID string) (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generating session token: %w", err)
	}
	token := hex.EncodeToString(raw)
	s.mu.Lock()
	now := s.now()
	s.sessions[token] = session{userID: userID, createdAt: now, expiresAt: now.Add(SessionTTL)}
	if s.byUser[userID] == nil {
		s.byUser[userID] = make(map[string]struct{})
	}
	s.byUser[userID][token] = struct{}{}
	s.mu.Unlock()
	return token, nil
}

// Validate reports whether token is live and extends its sliding TTL. It
// returns the user the token is bound to and rejects tokens past the configured
// absolute cap.
func (s *SessionStore) Validate(token string) (userID string, ok bool) {
	if token == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[token]
	if !ok {
		return "", false
	}
	now := s.now()
	if now.After(sess.expiresAt) || s.pastAbsoluteCap(sess, now) {
		s.forgetLocked(token, sess.userID)
		return "", false
	}
	sess.expiresAt = now.Add(SessionTTL)
	s.sessions[token] = sess
	return sess.userID, true
}

func (s *SessionStore) pastAbsoluteCap(sess session, now time.Time) bool {
	return s.absoluteCap > 0 && now.After(sess.createdAt.Add(s.absoluteCap))
}

func (s *SessionStore) forgetLocked(token, userID string) {
	delete(s.sessions, token)
	if tokens := s.byUser[userID]; tokens != nil {
		delete(tokens, token)
		if len(tokens) == 0 {
			delete(s.byUser, userID)
		}
	}
}

// Revoke invalidates a token and notifies the OnRevoke hooks once.
func (s *SessionStore) Revoke(token string) {
	s.mu.Lock()
	sess, ok := s.sessions[token]
	if !ok {
		s.mu.Unlock()
		return
	}
	s.forgetLocked(token, sess.userID)
	hooks := slices.Clone(s.onRevoke)
	s.mu.Unlock()
	notifyRevoked(hooks, []string{token}, sess.userID)
}

// RevokeUser invalidates every token bound to userID, returns them sorted, and
// notifies the OnRevoke hooks once with the whole batch.
func (s *SessionStore) RevokeUser(userID string) []string {
	s.mu.Lock()
	tokens := make([]string, 0, len(s.byUser[userID]))
	for token := range s.byUser[userID] {
		tokens = append(tokens, token)
		delete(s.sessions, token)
	}
	delete(s.byUser, userID)
	hooks := slices.Clone(s.onRevoke)
	s.mu.Unlock()
	if len(tokens) == 0 {
		return tokens
	}
	slices.Sort(tokens)
	notifyRevoked(hooks, tokens, userID)
	return tokens
}

// OnRevoke registers a hook that runs after tokens are revoked, outside the
// store lock and in registration order.
func (s *SessionStore) OnRevoke(hook func(tokens []string, userID string)) {
	if hook == nil {
		return
	}
	s.mu.Lock()
	s.onRevoke = append(s.onRevoke, hook)
	s.mu.Unlock()
}

func notifyRevoked(hooks []func(tokens []string, userID string), tokens []string, userID string) {
	for _, hook := range hooks {
		hook(slices.Clone(tokens), userID)
	}
}

// Authenticate atomically checks the ban state and records the result of one
// password attempt. It returns whether the password was accepted and whether
// the IP was already banned.
func (s *SessionStore) Authenticate(ip, candidate string) (authenticated, banned bool) {
	if !s.passwordSet {
		return false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	rec := s.failures[ip]
	if rec != nil {
		switch {
		case !rec.bannedUntil.IsZero():
			if now.Before(rec.bannedUntil) {
				return false, true
			}
			delete(s.failures, ip)
			rec = nil
		case !rec.countExpiresAt.IsZero() && !now.Before(rec.countExpiresAt):
			delete(s.failures, ip)
			rec = nil
		}
	}

	got := sha256.Sum256([]byte(candidate))
	if subtle.ConstantTimeCompare(got[:], s.passwordHash[:]) == 1 {
		delete(s.failures, ip)
		return true, false
	}

	if rec == nil {
		rec = &failureRecord{countExpiresAt: now.Add(failureWindow)}
		s.failures[ip] = rec
	}
	rec.count++
	if rec.count >= maxFailures {
		rec.count = 0
		rec.countExpiresAt = time.Time{}
		rec.bannedUntil = now.Add(banDuration)
		s.logger.Warn("banning ip after repeated login failures", "ip", ip, "ban", banDuration)
	}
	return false, false
}

func (s *SessionStore) janitor(ctx context.Context) {
	ticker := time.NewTicker(cleanupEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.purgeExpired()
		}
	}
}

func (s *SessionStore) purgeExpired() {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, sess := range s.sessions {
		if now.After(sess.expiresAt) || s.pastAbsoluteCap(sess, now) {
			s.forgetLocked(token, sess.userID)
		}
	}
	for ip, rec := range s.failures {
		expiresAt := rec.countExpiresAt
		if !rec.bannedUntil.IsZero() {
			expiresAt = rec.bannedUntil
		}
		if !expiresAt.IsZero() && !now.Before(expiresAt) {
			delete(s.failures, ip)
		}
	}
}
