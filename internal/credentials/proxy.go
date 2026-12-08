package credentials

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Proxy struct {
	store         *Store
	publicBaseURL *url.URL
	client        *http.Client
}

func NewProxy(store *Store, publicBaseURL string) (*Proxy, error) {
	parsed, err := url.Parse(publicBaseURL)
	if store == nil || err != nil || !validLoopbackBaseURL(parsed) {
		return nil, ErrInvalid
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 10
	transport.MaxConnsPerHost = 50
	transport.MaxResponseHeaderBytes = 1 << 20
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Proxy{store: store, publicBaseURL: parsed, client: client}, nil
}

// ManagedBaseURL returns the local provider endpoint only for a currently
// eligible user. The returned URL contains no placeholder or upstream origin.
func (p *Proxy) ManagedBaseURL(userID string, provider ProviderID) (string, error) {
	view, err := p.store.PublicView(userID, provider)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(p.publicBaseURL.String(), "/") + "/shared/" + url.PathEscape(string(view.Provider)), nil
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !remoteIsLoopback(r.RemoteAddr) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodConnect {
		http.Error(w, "invalid request method", http.StatusBadRequest)
		return
	}
	if !originForm(r) {
		http.Error(w, "invalid request target", http.StatusBadRequest)
		return
	}
	provider, suffix, ok := parseProxyPath(r)
	if !ok {
		http.Error(w, "invalid request path", http.StatusBadRequest)
		return
	}
	if !safePath(suffix) {
		http.Error(w, "invalid request path", http.StatusBadRequest)
		return
	}

	p.store.mu.Lock()
	value, exists := p.store.providers[provider]
	p.store.mu.Unlock()
	if !exists {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	token := placeholderFromHeader(value.AuthHeader, r.Header.Values(value.AuthHeader))
	if token.value != "" && strings.Contains(r.URL.RawQuery, token.value) {
		http.Error(w, "invalid request target", http.StatusBadRequest)
		return
	}
	credential, err := p.store.authorize(r.Context(), authorizeRequest{Provider: provider, Token: token})
	if errors.Is(err, ErrUnauthorized) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if errors.Is(err, ErrForbidden) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, "credential proxy unavailable", http.StatusBadGateway)
		return
	}
	target, err := upstreamURL(credential.BaseURL, suffix, r.URL.RawQuery)
	if err != nil {
		http.Error(w, "invalid request path", http.StatusBadRequest)
		return
	}
	outbound, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
	if err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	outbound.Header = r.Header.Clone()
	stripHeaders(outbound.Header)
	outbound.Header.Del(credential.AuthHeader)
	authValue := credential.APIKey
	if strings.EqualFold(credential.AuthHeader, "Authorization") {
		authValue = "Bearer " + authValue
	}
	outbound.Header.Set(credential.AuthHeader, authValue)
	outbound.Host = ""

	response, err := p.client.Do(outbound)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	responseHeaders := response.Header.Clone()
	stripHeaders(responseHeaders)
	for key, values := range responseHeaders {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(response.StatusCode)
	if _, err := io.Copy(w, response.Body); err != nil {
		return
	}
}

func validLoopbackBaseURL(parsed *url.URL) bool {
	if parsed == nil || !parsed.IsAbs() || parsed.User != nil || parsed.Hostname() == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Path != "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	return isLoopbackHost(parsed.Hostname())
}

func placeholderFromHeader(name string, values []string) PlaceholderToken {
	if len(values) != 1 {
		return PlaceholderToken{}
	}
	value := strings.TrimSpace(values[0])
	if strings.EqualFold(name, "Authorization") {
		scheme, token, ok := strings.Cut(value, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) != token ||
			strings.ContainsAny(token, " \t,") {
			return PlaceholderToken{}
		}
		value = token
	}
	if value == "" || strings.ContainsAny(value, "\r\n\t ,") {
		return PlaceholderToken{}
	}
	return PlaceholderToken{value: value}
}

func remoteIsLoopback(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	return err == nil && net.ParseIP(strings.Trim(host, "[]")) != nil && net.ParseIP(strings.Trim(host, "[]")).IsLoopback()
}

func originForm(r *http.Request) bool {
	return r.RequestURI != "" && strings.HasPrefix(r.RequestURI, "/") &&
		!strings.HasPrefix(r.RequestURI, "//") && !r.URL.IsAbs() && r.URL.Host == "" &&
		r.RequestURI == r.URL.RequestURI()
}

func parseProxyPath(r *http.Request) (ProviderID, string, bool) {
	escaped := r.URL.EscapedPath()
	decoded, err := url.PathUnescape(escaped)
	if err != nil || strings.Contains(strings.ToLower(escaped), "%2f") ||
		strings.Contains(strings.ToLower(escaped), "%5c") || strings.Contains(strings.ToLower(escaped), "%25") ||
		strings.Contains(decoded, "\\") {
		return "", "", false
	}
	const prefix = "/shared/"
	if !strings.HasPrefix(decoded, prefix) {
		return "", "", false
	}
	providerPart, suffix, found := strings.Cut(strings.TrimPrefix(decoded, prefix), "/")
	if !found || !validProvider(ProviderID(providerPart)) || suffix == "" {
		return "", "", false
	}
	return ProviderID(providerPart), "/" + suffix, true
}

func safePath(path string) bool {
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") ||
		strings.Contains(path, "\\") || strings.ContainsRune(path, '\x00') {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func upstreamURL(rawBase, suffix, rawQuery string) (string, error) {
	base, err := url.Parse(rawBase)
	if err != nil || !safePath(suffix) {
		return "", ErrInvalid
	}
	base.Path = strings.TrimRight(base.Path, "/") + suffix
	base.RawPath = ""
	base.RawQuery = rawQuery
	base.Fragment = ""
	return base.String(), nil
}

func stripHeaders(header http.Header) {
	connectionTokens := strings.Split(header.Get("Connection"), ",")
	for _, token := range connectionTokens {
		header.Del(strings.TrimSpace(token))
	}
	for key := range header {
		if isHopByHop(key) || strings.EqualFold(key, "x-api-key") ||
			strings.EqualFold(key, "api-key") || strings.EqualFold(key, "x-goog-api-key") ||
			strings.EqualFold(key, "authorization") || strings.EqualFold(key, "cookie") ||
			strings.EqualFold(key, "host") || strings.EqualFold(key, "x-auth-token") ||
			strings.EqualFold(key, "x-access-token") ||
			strings.EqualFold(key, "forwarded") || strings.HasPrefix(strings.ToLower(key), "x-forwarded-") {
			header.Del(key)
		}
	}
}

func isHopByHop(header string) bool {
	switch strings.ToLower(header) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade":
		return true
	default:
		return false
	}
}

var _ http.Handler = (*Proxy)(nil)
