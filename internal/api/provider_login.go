// allow: SIZE_OK — Provider login flows and one-shot RPC share one user-held engine lifecycle.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge"
	"github.com/DevNewbie1826/omo-webchat/internal/wscontract"
)

var (
	ErrProviderLoginConflict  = errors.New("provider login already active for user")
	ErrLoginUnsupportedRemote = errors.New("provider login requires a local callback")
	ErrProviderPromptRefused  = errors.New("provider prompt answer refused")
	ErrProviderLoginClosed    = errors.New("provider login manager is closed")
	ErrProviderLogin          = errors.New("provider login failed")
)

// ProviderRPCClient is the RPC surface used by provider login operations.
type ProviderRPCClient interface {
	Call(context.Context, omorpc.Command) (*omorpc.Response, error)
	Notify(context.Context, omorpc.Notification) error
	Events() <-chan *omorpc.Event
	Close() error
}

// ProviderLoginEngine is the leased engine surface used by provider flows.
// Run adapts engines.Engine.Client, DialAttach and Done into these fields.
type ProviderLoginEngine struct {
	Client     ProviderRPCClient
	DialAttach func(context.Context) (ProviderRPCClient, error)
	Done       <-chan struct{}
}

// ProviderAPIKeyLogin contains one user's provider key credentials.
type ProviderAPIKeyLogin struct {
	Provider string
	Key      string
	Region   string
}

// ProviderLogoutRequest selects an optional credential slot to remove.
type ProviderLogoutRequest struct {
	Provider string
	SlotID   string
}

// ProviderEngineAcquire leases the authenticated user's engine until release.
type ProviderEngineAcquire func(context.Context, string) (ProviderLoginEngine, func(), error)

// ProviderFrameBroadcast sends a provider frame to the target user's sockets.
type ProviderFrameBroadcast func(string, wscontract.ServerFrame)

// ProviderCredentialsChanged refreshes user state after credentials change.
type ProviderCredentialsChanged func(context.Context, string) error

type ProviderLoginManagerConfig struct {
	Acquire   ProviderEngineAcquire
	Broadcast ProviderFrameBroadcast
	Recompose ProviderCredentialsChanged
}

// ProviderLoginManager owns provider RPC flows and their engine leases.
type ProviderLoginManager struct {
	acquire   ProviderEngineAcquire
	broadcast ProviderFrameBroadcast
	recompose ProviderCredentialsChanged
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	wg        sync.WaitGroup
	flows     map[string]*providerLoginFlow
	closed    bool
}

type providerLoginFlow struct {
	userID   string
	provider string
	attached ProviderRPCClient
	release  func()
	ctx      context.Context
	cancel   context.CancelFunc
	started  chan providerLoginResult
	done     chan struct{}
	once     sync.Once
	mu       sync.Mutex
	prompts  map[string]providerPrompt
	manager  *ProviderLoginManager
}

type providerLoginResult struct {
	url string
	err error
}

type providerPrompt struct {
	id      string
	kind    string
	options []string
}

// NewProviderLoginManager builds a manager for per-user provider operations.
func NewProviderLoginManager(ctx context.Context, config ProviderLoginManagerConfig) *ProviderLoginManager {
	ctx, cancel := context.WithCancel(ctx)
	return &ProviderLoginManager{
		acquire: config.Acquire, broadcast: config.Broadcast, recompose: config.Recompose,
		ctx: ctx, cancel: cancel, flows: make(map[string]*providerLoginFlow),
	}
}

func (m *ProviderLoginManager) acquireForUser(ctx context.Context, userID string) (ProviderLoginEngine, func(), error) {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return ProviderLoginEngine{}, nil, ErrProviderLoginClosed
	}
	engine, release, err := m.acquire(ctx, userID)
	if err != nil {
		return ProviderLoginEngine{}, nil, ErrProviderLogin
	}
	return engine, release, nil
}

func (m *ProviderLoginManager) List(ctx context.Context, principal auth.Principal) (json.RawMessage, error) {
	engine, release, err := m.acquireForUser(ctx, principal.UserID)
	if err != nil {
		return nil, err
	}
	defer release()
	response, err := engine.Client.Call(ctx, omorpc.GetAuthProviders{})
	if err != nil || response == nil || !response.Success {
		return nil, ErrProviderLogin
	}
	return append(json.RawMessage(nil), response.Data...), nil
}

func (m *ProviderLoginManager) LoginStart(ctx context.Context, principal auth.Principal, provider string) (string, error) {
	engine, release, err := m.acquireForUser(ctx, principal.UserID)
	if err != nil {
		return "", err
	}
	attached, err := engine.DialAttach(ctx)
	if err != nil {
		release()
		return "", ErrProviderLogin
	}
	flowCtx, cancel := context.WithCancel(m.ctx)
	flow := &providerLoginFlow{
		userID: principal.UserID, provider: provider, attached: attached,
		release: release, ctx: flowCtx, cancel: cancel,
		started: make(chan providerLoginResult, 1), done: make(chan struct{}),
		prompts: make(map[string]providerPrompt), manager: m,
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return "", flow.releaseBeforeStart(ErrProviderLoginClosed)
	}
	if m.flows[principal.UserID] != nil {
		m.mu.Unlock()
		return "", flow.releaseBeforeStart(ErrProviderLoginConflict)
	}
	m.flows[principal.UserID] = flow
	m.wg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.wg.Done()
		flow.readEvents(engine.Done)
	}()
	response, err := attached.Call(ctx, omorpc.LoginStart{Provider: provider})
	if err != nil || response == nil || !response.Success {
		flow.finish(false)
		return "", ErrProviderLogin
	}
	select {
	case result := <-flow.started:
		return result.url, result.err
	case <-flow.done:
		select {
		case result := <-flow.started:
			return result.url, result.err
		default:
			return "", ErrProviderLogin
		}
	case <-ctx.Done():
		if flow.requestCancel(flow.ctx) != nil {
			flow.finish(false)
		}
		return "", ErrProviderLogin
	}
}

func (f *providerLoginFlow) releaseBeforeStart(result error) error {
	f.cancel()
	if err := f.attached.Close(); err != nil {
		result = errors.Join(result, ErrProviderLogin)
	}
	f.release()
	return result
}

func (m *ProviderLoginManager) LoginAPIKey(ctx context.Context, principal auth.Principal, login ProviderAPIKeyLogin) error {
	engine, release, err := m.acquireForUser(ctx, principal.UserID)
	if err != nil {
		return err
	}
	response, callErr := engine.Client.Call(ctx, omorpc.LoginAPIKey{
		Provider: login.Provider, Key: login.Key, Region: login.Region,
	})
	release()
	if callErr != nil || response == nil || !response.Success {
		return ErrProviderLogin
	}
	if m.recompose != nil && m.recompose(ctx, principal.UserID) != nil {
		return ErrProviderLogin
	}
	return nil
}

func (m *ProviderLoginManager) Logout(ctx context.Context, principal auth.Principal, request ProviderLogoutRequest) error {
	engine, release, err := m.acquireForUser(ctx, principal.UserID)
	if err != nil {
		return err
	}
	response, callErr := engine.Client.Call(ctx, omorpc.Logout{
		Provider: request.Provider, SlotID: request.SlotID,
	})
	release()
	if callErr != nil || response == nil || !response.Success {
		return ErrProviderLogin
	}
	if m.recompose != nil && m.recompose(ctx, principal.UserID) != nil {
		return ErrProviderLogin
	}
	return nil
}

func (m *ProviderLoginManager) Cancel(ctx context.Context, principal auth.Principal) error {
	m.mu.Lock()
	flow := m.flows[principal.UserID]
	m.mu.Unlock()
	if flow == nil {
		return ErrProviderPromptRefused
	}
	if err := flow.requestCancel(ctx); err != nil {
		return ErrProviderLogin
	}
	select {
	case <-flow.done:
		return nil
	case <-ctx.Done():
		return ErrProviderLogin
	}
}

func (m *ProviderLoginManager) Answer(ctx context.Context, answer wsbridge.ProviderPromptAnswer) error {
	m.mu.Lock()
	flow := m.flows[answer.Principal.UserID]
	m.mu.Unlock()
	if flow == nil {
		return ErrProviderPromptRefused
	}
	flow.mu.Lock()
	prompt, ok := flow.prompts[answer.RequestID]
	if !ok {
		flow.mu.Unlock()
		return ErrProviderPromptRefused
	}
	if prompt.kind == "select" && !containsProviderOption(prompt.options, answer.Value) {
		flow.mu.Unlock()
		return ErrProviderPromptRefused
	}
	delete(flow.prompts, answer.RequestID)
	flow.mu.Unlock()
	value, err := json.Marshal(answer.Value)
	if err != nil {
		return ErrProviderPromptRefused
	}
	if err := flow.attached.Notify(ctx, omorpc.ExtensionUIResponse{ID: prompt.id, Value: value}); err != nil {
		return ErrProviderLogin
	}
	return nil
}

func (m *ProviderLoginManager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	flows := make([]*providerLoginFlow, 0, len(m.flows))
	for _, flow := range m.flows {
		flows = append(flows, flow)
	}
	m.mu.Unlock()
	var failed bool
	for _, flow := range flows {
		if err := flow.requestCancel(ctx); err != nil {
			failed = true
		}
		flow.finish(false)
	}
	m.wg.Wait()
	if failed {
		return ErrProviderLogin
	}
	return nil
}

func (f *providerLoginFlow) requestCancel(ctx context.Context) error {
	response, err := f.attached.Call(ctx, omorpc.LoginCancel{Provider: f.provider})
	if err != nil || response == nil || !response.Success {
		return ErrProviderLogin
	}
	return nil
}

func (f *providerLoginFlow) readEvents(engineDone <-chan struct{}) {
	for {
		select {
		case event, ok := <-f.attached.Events():
			if !ok {
				f.finish(false)
				return
			}
			f.handleEvent(event)
		case <-engineDone:
			f.finish(false)
			return
		case <-f.ctx.Done():
			return
		}
	}
}

func (f *providerLoginFlow) handleEvent(event *omorpc.Event) {
	switch event.Type {
	case "auth_login_url":
		var payload struct {
			Provider string `json:"provider"`
			URL      string `json:"url"`
		}
		if json.Unmarshal(event.Raw, &payload) != nil || payload.Provider != f.provider {
			return
		}
		if localCallback(payload.URL) {
			loginErr := f.cancelForUnsupportedRemote()
			select {
			case f.started <- providerLoginResult{err: loginErr}:
			default:
			}
			return
		}
		select {
		case f.started <- providerLoginResult{url: payload.URL}:
		default:
		}
	case "auth_login_progress":
		var payload struct {
			Provider string `json:"provider"`
			Text     string `json:"text"`
		}
		if json.Unmarshal(event.Raw, &payload) == nil && payload.Provider == f.provider &&
			loginProgressHasLocalCallback(payload.Text) {
			loginErr := f.cancelForUnsupportedRemote()
			select {
			case f.started <- providerLoginResult{err: loginErr}:
			default:
			}
		}
	case "extension_ui_request":
		f.prompt(event.Raw)
	case "auth_login_end":
		var payload struct {
			Provider string `json:"provider"`
			Success  bool   `json:"success"`
		}
		if json.Unmarshal(event.Raw, &payload) == nil && payload.Provider == f.provider {
			f.finish(payload.Success)
		}
	}
}

func (f *providerLoginFlow) cancelForUnsupportedRemote() error {
	if err := f.requestCancel(f.ctx); err != nil {
		f.finish(false)
		return errors.Join(ErrLoginUnsupportedRemote, err)
	}
	return ErrLoginUnsupportedRemote
}

func (f *providerLoginFlow) prompt(raw json.RawMessage) {
	var payload struct {
		ID          string   `json:"id"`
		Method      string   `json:"method"`
		Title       string   `json:"title"`
		Placeholder string   `json:"placeholder"`
		Kind        string   `json:"kind"`
		PromptType  string   `json:"promptType"`
		InputType   string   `json:"inputType"`
		Options     []string `json:"options"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.ID == "" {
		return
	}
	if payload.Method != "input" && payload.Method != "select" {
		return
	}
	kind := "text"
	if payload.Method == "select" {
		kind = "select"
	} else {
		hint := strings.ToLower(payload.Kind + " " + payload.PromptType + " " + payload.InputType)
		promptText := strings.ToLower(payload.Title + " " + payload.Placeholder)
		switch {
		case strings.Contains(hint, "secret"):
			kind = "secret"
		case strings.Contains(hint, "manual") || strings.Contains(promptText, "manual code") ||
			(strings.Contains(promptText, "paste") && strings.Contains(promptText, "code")):
			kind = "manual_code"
		}
	}
	f.mu.Lock()
	f.prompts[payload.ID] = providerPrompt{id: payload.ID, kind: kind, options: append([]string(nil), payload.Options...)}
	f.mu.Unlock()
	if f.manager.broadcast != nil {
		f.manager.broadcast(f.userID, wscontract.ProviderPromptFrame{
			Type: "provider.prompt", Provider: f.provider, RequestID: payload.ID,
			Kind: kind, Message: payload.Title, Options: payload.Options,
		})
	}
}

func (f *providerLoginFlow) finish(success bool) {
	f.once.Do(func() {
		f.cancel()
		closeErr := f.attached.Close()
		f.release()
		f.manager.mu.Lock()
		delete(f.manager.flows, f.userID)
		f.manager.mu.Unlock()
		if success && f.manager.recompose != nil {
			if f.manager.recompose(f.manager.ctx, f.userID) != nil {
				success = false
			}
		}
		if closeErr != nil {
			success = false
		}
		if f.manager.broadcast != nil {
			f.manager.broadcast(f.userID, wscontract.ProviderLoginFrame{
				Type: "provider.login", Provider: f.provider, Success: success,
			})
		}
		close(f.done)
	})
}

func localCallback(raw string) bool {
	if isLoopbackCallback(raw) {
		return true
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return isLoopbackCallback(parsed.Query().Get("redirect_uri"))
}

func loginProgressHasLocalCallback(text string) bool {
	for _, field := range strings.Fields(text) {
		address := strings.Trim(field, `"'<>.,;:()`)
		if isLoopbackCallback(address) {
			return true
		}
	}
	return false
}

func isLoopbackCallback(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := parsed.Hostname()
	if host == "" {
		host, _, err = net.SplitHostPort(raw)
		if err != nil {
			host = raw
		}
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func containsProviderOption(options []string, value string) bool {
	for _, option := range options {
		if option == value {
			return true
		}
	}
	return false
}
