package auth

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.now = c.now.Add(d)
}

func newTestStore(t *testing.T, clock *fakeClock, opts ...Option) *SessionStore {
	t.Helper()
	return newSessionStore(t.Context(), "correct-password", slog.New(slog.NewTextHandler(io.Discard, nil)), clock.Now, opts...)
}

func TestAuthenticateRejectsEverythingWithoutAConfiguredPassword(t *testing.T) {
	store := newSessionStore(t.Context(), "", slog.New(slog.NewTextHandler(io.Discard, nil)), newFakeClock().Now)
	for _, candidate := range []string{"", " ", "anything"} {
		if authenticated, banned := store.Authenticate("10.0.0.1", candidate); authenticated || banned {
			t.Fatalf("Authenticate(%q) with no configured password = (%v, %v), want (false, false)", candidate, authenticated, banned)
		}
	}
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, time.August, 29, 12, 0, 0, 0, time.UTC)}
}

// allowAll is the password-only resolver: every token's user is an admin.
func allowAll(userID string) (Principal, bool) {
	return Principal{UserID: userID, Admin: true}, true
}

func requireRejected(t *testing.T, store *SessionStore, ip string) {
	t.Helper()
	authenticated, banned := store.Authenticate(ip, "wrong-password")
	if authenticated || banned {
		t.Fatalf("failed attempt = (%v, %v), want (false, false)", authenticated, banned)
	}
}

func requireBanned(t *testing.T, store *SessionStore, ip string) {
	t.Helper()
	authenticated, banned := store.Authenticate(ip, "wrong-password")
	if authenticated || !banned {
		t.Fatalf("banned attempt = (%v, %v), want (false, true)", authenticated, banned)
	}
}

func requireForgotten(t *testing.T, store *SessionStore, token, userID string) {
	t.Helper()
	store.mu.Lock()
	_, inSessions := store.sessions[token]
	_, inIndex := store.byUser[userID][token]
	_, userIndexed := store.byUser[userID]
	store.mu.Unlock()
	if inSessions || inIndex || userIndexed {
		t.Fatalf("token %q for %q left behind (session=%v index=%v userIndexed=%v)", token, userID, inSessions, inIndex, userIndexed)
	}
}

func TestFailuresSurviveCleanupAndAccumulateToBan(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)

	for range maxFailures / 2 {
		for range 2 {
			requireRejected(t, store, "192.0.2.1")
		}
		clock.Advance(cleanupEvery)
		store.purgeExpired()
	}

	requireBanned(t, store, "192.0.2.1")
}

func TestFailureCountExpiresAfterWindow(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	const ip = "192.0.2.2"

	for range maxFailures - 1 {
		requireRejected(t, store, ip)
	}
	clock.Advance(failureWindow)
	store.purgeExpired()

	store.mu.Lock()
	_, exists := store.failures[ip]
	store.mu.Unlock()
	if exists {
		t.Fatal("failure record survived the counting window")
	}

	for range maxFailures - 1 {
		requireRejected(t, store, ip)
	}
	requireRejected(t, store, ip)
	requireBanned(t, store, ip)
}

func TestBanExpires(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	const ip = "192.0.2.3"

	for range maxFailures {
		requireRejected(t, store, ip)
	}
	requireBanned(t, store, ip)

	clock.Advance(banDuration)
	store.purgeExpired()
	requireRejected(t, store, ip)
}

func TestSuccessfulLoginResetsFailureCount(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	const ip = "192.0.2.4"

	for range maxFailures - 1 {
		requireRejected(t, store, ip)
	}
	authenticated, banned := store.Authenticate(ip, "correct-password")
	if !authenticated || banned {
		t.Fatalf("successful attempt = (%v, %v), want (true, false)", authenticated, banned)
	}

	for range maxFailures - 1 {
		requireRejected(t, store, ip)
	}
	requireRejected(t, store, ip)
	requireBanned(t, store, ip)
}

func TestTokenExpiry(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	token, err := store.Create(t.Context(), "user-1")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	clock.Advance(SessionTTL + time.Nanosecond)
	store.purgeExpired()
	if _, ok := store.Validate(token); ok {
		t.Fatal("Validate() accepted an expired token")
	}
}

func TestValidationSlidesTokenTTL(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	token, err := store.Create(t.Context(), "user-1")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	clock.Advance(18 * time.Hour)
	if _, ok := store.Validate(token); !ok {
		t.Fatal("Validate() rejected a live token")
	}
	clock.Advance(18 * time.Hour)
	if _, ok := store.Validate(token); !ok {
		t.Fatal("Validate() did not extend the token TTL")
	}
	clock.Advance(SessionTTL + time.Nanosecond)
	if _, ok := store.Validate(token); ok {
		t.Fatal("Validate() accepted a token after its sliding TTL elapsed")
	}
}

func TestRevoke(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	token, err := store.Create(t.Context(), "user-1")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, ok := store.Validate(token); !ok {
		t.Fatal("Validate() rejected a newly created token")
	}

	store.Revoke(token)
	if _, ok := store.Validate(token); ok {
		t.Fatal("Validate() accepted a revoked token")
	}
	if _, ok := store.Validate(""); ok {
		t.Fatal("Validate() accepted an empty token")
	}
}

func TestAuthenticateConcurrentFailuresBanAtThreshold(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)

	const attempts = maxFailures * 3
	start := make(chan struct{})
	results := make(chan struct {
		authenticated bool
		banned        bool
	}, attempts)
	var wg sync.WaitGroup
	for range attempts {
		wg.Go(func() {
			<-start
			authenticated, banned := store.Authenticate("192.0.2.5", "wrong-password")
			results <- struct {
				authenticated bool
				banned        bool
			}{authenticated, banned}
		})
	}

	close(start)
	wg.Wait()
	close(results)

	var admitted, rejected int
	for result := range results {
		if result.authenticated {
			t.Error("incorrect password was authenticated")
		}
		if result.banned {
			rejected++
		} else {
			admitted++
		}
	}
	if admitted != maxFailures {
		t.Fatalf("failed attempts admitted = %d, want %d", admitted, maxFailures)
	}
	if rejected != attempts-maxFailures {
		t.Fatalf("failed attempts rejected as banned = %d, want %d", rejected, attempts-maxFailures)
	}
}

func TestMiddlewareRequiresValidSession(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	handler := store.Middleware(allowAll, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("request without token status = %d, want %d", unauthorized.Code, http.StatusUnauthorized)
	}

	token, err := store.Create(t.Context(), "user-1")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	authorized := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(&http.Cookie{Name: CookieName, Value: token})
	handler.ServeHTTP(authorized, request)
	if authorized.Code != http.StatusNoContent {
		t.Fatalf("request with token status = %d, want %d", authorized.Code, http.StatusNoContent)
	}
}

func TestValidateReturnsBoundUserID(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	token, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	userID, ok := store.Validate(token)
	if !ok || userID != "user-a" {
		t.Fatalf("Validate() = (%q, %v), want (%q, true)", userID, ok, "user-a")
	}
	if userID, ok := store.Validate(""); ok || userID != "" {
		t.Fatalf("Validate(empty) = (%q, %v), want (\"\", false)", userID, ok)
	}
}

// TestAbsoluteCap proves the 30-day absolute cap used by sso-dev and
// multi-user mode: constant activity keeps the sliding TTL alive, but the
// token dies one second after its 30th day regardless.
func TestAbsoluteCap(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock, WithAbsoluteCap(SessionAbsoluteCap))
	token, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	for elapsed := 12 * time.Hour; elapsed <= SessionAbsoluteCap; elapsed += 12 * time.Hour {
		clock.Advance(12 * time.Hour)
		userID, ok := store.Validate(token)
		if !ok || userID != "user-a" {
			t.Fatalf("Validate() after %v of continuous activity = (%q, %v), want a live token", elapsed, userID, ok)
		}
	}

	clock.Advance(time.Second)
	if userID, ok := store.Validate(token); ok {
		t.Fatalf("Validate() at the 30-day cap + 1s = (%q, %v), want rejection", userID, ok)
	}
	if _, ok := store.Validate(token); ok {
		t.Fatal("Validate() accepted a capped token on a later attempt")
	}
	requireForgotten(t, store, token, "user-a")
}

func TestAbsoluteCapDisabledInPasswordOnlyMode(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	token, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	for elapsed := 12 * time.Hour; elapsed <= SessionAbsoluteCap; elapsed += 12 * time.Hour {
		clock.Advance(12 * time.Hour)
		if _, ok := store.Validate(token); !ok {
			t.Fatalf("Validate() after %v = false, want the sliding-only lifetime of password-only mode", elapsed)
		}
	}
	clock.Advance(time.Second)
	if _, ok := store.Validate(token); !ok {
		t.Fatal("Validate() at 30d+1s rejected a token although no absolute cap is configured")
	}
	clock.Advance(SessionTTL + time.Nanosecond)
	if _, ok := store.Validate(token); ok {
		t.Fatal("Validate() accepted a token after its sliding TTL elapsed")
	}
}

func TestRevokeUser(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	first, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	second, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	other, err := store.Create(t.Context(), "user-b")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	revoked := store.RevokeUser("user-a")
	want := []string{first, second}
	slices.Sort(revoked)
	slices.Sort(want)
	if !slices.Equal(revoked, want) {
		t.Fatalf("RevokeUser() = %v, want %v", revoked, want)
	}
	for _, token := range []string{first, second} {
		if _, ok := store.Validate(token); ok {
			t.Fatal("Validate() accepted a token revoked with its user")
		}
	}
	if userID, ok := store.Validate(other); !ok || userID != "user-b" {
		t.Fatalf("Validate() of another user's token = (%q, %v), want (%q, true)", userID, ok, "user-b")
	}
	if got := store.RevokeUser("user-a"); len(got) != 0 {
		t.Fatalf("second RevokeUser() = %v, want no tokens", got)
	}
	if got := store.RevokeUser("missing"); len(got) != 0 {
		t.Fatalf("RevokeUser(unknown) = %v, want no tokens", got)
	}
	requireForgotten(t, store, first, "user-a")
}

func TestRevokedTokenStaysRejected(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	token, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	store.Revoke(token)

	handler := store.Middleware(allowAll, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for attempt := range 2 {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.AddCookie(&http.Cookie{Name: CookieName, Value: token})
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("middleware attempt %d with a revoked token = %d, want %d", attempt+1, recorder.Code, http.StatusUnauthorized)
		}
	}
	for attempt := range 3 {
		if userID, ok := store.Validate(token); ok {
			t.Fatalf("Validate() attempt %d after Revoke() = (%q, %v), want rejection", attempt+1, userID, ok)
		}
	}
	resumed, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if resumed == token {
		t.Fatal("resumed session reused the revoked token")
	}
	if userID, ok := store.Validate(resumed); !ok || userID != "user-a" {
		t.Fatalf("Validate(resumed) = (%q, %v), want (%q, true)", userID, ok, "user-a")
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(&http.Cookie{Name: CookieName, Value: resumed})
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("middleware with a resumed token = %d, want %d", recorder.Code, http.StatusNoContent)
	}
}

func TestOnRevoke(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	first, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	second, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	other, err := store.Create(t.Context(), "user-b")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	type notification struct {
		hook   int
		tokens []string
		userID string
	}
	var mu sync.Mutex
	var got []notification
	record := func(hook int) func([]string, string) {
		return func(tokens []string, userID string) {
			sorted := slices.Clone(tokens)
			slices.Sort(sorted)
			mu.Lock()
			got = append(got, notification{hook: hook, tokens: sorted, userID: userID})
			mu.Unlock()
		}
	}
	store.OnRevoke(record(1))
	store.OnRevoke(record(2))

	store.Revoke(other)
	sortedPair := []string{first, second}
	slices.Sort(sortedPair)
	store.RevokeUser("user-a")
	store.RevokeUser("user-a")
	store.Revoke("unknown-token")

	mu.Lock()
	defer mu.Unlock()
	want := []notification{
		{hook: 1, tokens: []string{other}, userID: "user-b"},
		{hook: 2, tokens: []string{other}, userID: "user-b"},
		{hook: 1, tokens: sortedPair, userID: "user-a"},
		{hook: 2, tokens: sortedPair, userID: "user-a"},
	}
	if len(got) != len(want) {
		t.Fatalf("OnRevoke notifications = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].hook != want[i].hook || got[i].userID != want[i].userID || !slices.Equal(got[i].tokens, want[i].tokens) {
			t.Fatalf("notification %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestOnRevokeHooksRunOutsideLock(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	token, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	kept, err := store.Create(t.Context(), "user-b")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	done := make(chan struct{})
	store.OnRevoke(func([]string, string) {
		// Validate takes the store lock, so this deadlocks if the hook is
		// invoked while the lock is still held.
		if _, ok := store.Validate(kept); !ok {
			t.Error("Validate() inside the hook rejected a live token")
		}
		close(done)
	})

	go store.Revoke(token)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("OnRevoke hook did not run outside the session lock")
	}
	if _, ok := store.Validate(kept); !ok {
		t.Fatal("Validate() rejected the untouched token")
	}
}

func TestMiddlewarePrincipal(t *testing.T) {
	clock := newFakeClock()
	store := newTestStore(t, clock)
	users := map[string]Principal{
		"user-a": {UserID: "user-a", Admin: true},
	}
	var resolves int
	resolve := func(userID string) (Principal, bool) {
		resolves++
		principal, ok := users[userID]
		return principal, ok
	}
	var mu sync.Mutex
	var seen []Principal
	handler := store.Middleware(resolve, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := PrincipalFrom(r.Context())
		if !ok {
			t.Error("PrincipalFrom() found no principal in the request context")
		}
		mu.Lock()
		seen = append(seen, principal)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))

	if _, found := PrincipalFrom(t.Context()); found {
		t.Fatal("PrincipalFrom() invented a principal for an empty context")
	}

	token, err := store.Create(t.Context(), "user-a")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	request := func(token string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: CookieName, Value: token})
		}
		return r
	}

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, request(""))
	if unauthorized.Code != http.StatusUnauthorized || !strings.Contains(unauthorized.Body.String(), "authentication required") {
		t.Fatalf("request without token = %d %q, want 401 authentication required", unauthorized.Code, unauthorized.Body.String())
	}

	authorized := httptest.NewRecorder()
	handler.ServeHTTP(authorized, request(token))
	if authorized.Code != http.StatusNoContent {
		t.Fatalf("request with token status = %d, want %d", authorized.Code, http.StatusNoContent)
	}
	mu.Lock()
	first := seen[0]
	mu.Unlock()
	if want := (Principal{UserID: "user-a", Admin: true, Token: token}); first != want {
		t.Fatalf("request principal = %+v, want %+v", first, want)
	}

	users["user-a"] = Principal{UserID: "user-a"}
	demoted := httptest.NewRecorder()
	handler.ServeHTTP(demoted, request(token))
	if demoted.Code != http.StatusNoContent {
		t.Fatalf("second request status = %d, want %d", demoted.Code, http.StatusNoContent)
	}
	mu.Lock()
	second := seen[1]
	mu.Unlock()
	if want := (Principal{UserID: "user-a", Token: token}); second != want {
		t.Fatalf("re-resolved principal = %+v, want %+v", second, want)
	}
	if resolves != 2 {
		t.Fatalf("resolve calls = %d, want 2", resolves)
	}

	revoked := make(chan []string, 1)
	store.OnRevoke(func(tokens []string, userID string) {
		if userID == "user-disabled" {
			revoked <- tokens
		}
	})
	disabledToken, err := store.Create(t.Context(), "user-disabled")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	rejected := httptest.NewRecorder()
	handler.ServeHTTP(rejected, request(disabledToken))
	if rejected.Code != http.StatusUnauthorized {
		t.Fatalf("request for an unresolvable user = %d, want 401", rejected.Code)
	}
	if _, ok := store.Validate(disabledToken); ok {
		t.Fatal("Validate() accepted the token of an unresolvable user")
	}
	select {
	case tokens := <-revoked:
		if len(tokens) != 1 || tokens[0] != disabledToken {
			t.Fatalf("OnRevoke tokens = %v, want [%s]", tokens, disabledToken)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnRevoke hook was not called for the revoked token")
	}
}
