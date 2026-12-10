package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/config"
)

type toolCall struct {
	op, userID, name, content string
}

type toolControllerStub struct {
	calls chan toolCall
	err   error
}

func (s toolControllerStub) ListTools(_ context.Context, userID string) ([]accounts.Tool, error) {
	s.calls <- toolCall{op: "list", userID: userID}
	return []accounts.Tool{{Name: "rg", Size: 3}}, s.err
}

func (s toolControllerStub) InstallTool(_ context.Context, userID, name string, content io.Reader) (accounts.Tool, error) {
	data, err := io.ReadAll(content)
	if err != nil {
		return accounts.Tool{}, err
	}
	s.calls <- toolCall{op: "install", userID: userID, name: name, content: string(data)}
	return accounts.Tool{Name: name, Size: int64(len(data))}, s.err
}

func (s toolControllerStub) RemoveTool(_ context.Context, userID, name string) error {
	s.calls <- toolCall{op: "remove", userID: userID, name: name}
	return s.err
}

func newToolRouteServer(t *testing.T, cfg *config.Config, stub toolControllerStub, fetch *http.Client) authzFixture {
	t.Helper()
	fixture := newAuthzFixture(t)
	fixture.server = New(t.Context(), cfg, nil, fixture.server.sessions, nil, http.NotFoundHandler(),
		slog.New(slog.NewTextHandler(io.Discard, nil)), WithIdentity(fixture.identities, nil), WithTools(stub))
	fixture.server.toolHTTP = fetch
	return fixture
}

func (f authzFixture) toolRequest(request *http.Request, user string) *httptest.ResponseRecorder {
	return serveAs(f.server.Handler(), f.tokens[user], request)
}

func toolUpload(t *testing.T, name, filename, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if name != "" {
		_ = form.WriteField("name", name)
	}
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte(content))
	_ = form.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/me/tools", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	return request
}

func toolFetch(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/api/me/tools/fetch", strings.NewReader(body))
}

func TestToolRoutesActForTheSignedInUserOnly(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("binary:" + r.URL.Path))
	}))
	defer upstream.Close()
	stub := toolControllerStub{calls: make(chan toolCall, 8)}
	f := newToolRouteServer(t, &config.Config{MultiUser: true}, stub, newToolFetchClient(upstream.Client().Transport))
	const editor = "editor"

	response := f.toolRequest(httptest.NewRequest(http.MethodGet, "/api/me/tools", nil), "editor")
	var listed struct {
		Tools []accounts.Tool `json:"tools"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil || response.Code != http.StatusOK || len(listed.Tools) != 1 {
		t.Fatalf("list = %d %s", response.Code, response.Body.String())
	}
	if call := <-stub.calls; call != (toolCall{op: "list", userID: editor}) {
		t.Fatalf("list call = %+v", call)
	}

	// An explicit name wins over the uploaded file name.
	if response := f.toolRequest(toolUpload(t, "jq", "jq-linux-amd64", "ELF"), "editor"); response.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", response.Code, response.Body.String())
	}
	if call := <-stub.calls; call != (toolCall{op: "install", userID: editor, name: "jq", content: "ELF"}) {
		t.Fatalf("upload call = %+v", call)
	}
	if response := f.toolRequest(toolUpload(t, "", "fd", "ELF2"), "editor"); response.Code != http.StatusCreated {
		t.Fatalf("upload without name = %d %s", response.Code, response.Body.String())
	}
	if call := <-stub.calls; call.name != "fd" || call.content != "ELF2" {
		t.Fatalf("upload-by-filename call = %+v", call)
	}

	// The server downloads; the name defaults to the URL's last segment.
	if response := f.toolRequest(toolFetch(`{"url":"`+upstream.URL+`/releases/rg"}`), "editor"); response.Code != http.StatusCreated {
		t.Fatalf("fetch = %d %s", response.Code, response.Body.String())
	}
	if call := <-stub.calls; call != (toolCall{op: "install", userID: editor, name: "rg", content: "binary:/releases/rg"}) {
		t.Fatalf("fetch call = %+v", call)
	}

	if response := f.toolRequest(httptest.NewRequest(http.MethodDelete, "/api/me/tools/rg", nil), "editor"); response.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", response.Code, response.Body.String())
	}
	if call := <-stub.calls; call != (toolCall{op: "remove", userID: editor, name: "rg"}) {
		t.Fatalf("delete call = %+v", call)
	}
}

func TestToolFetchRefusesUnsafeURLsAndFailedDownloads(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-http":
			http.Redirect(w, r, "http://example.com/tool", http.StatusFound)
		case "/to-https":
			http.Redirect(w, r, "/tool", http.StatusFound)
		case "/missing":
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer upstream.Close()
	stub := toolControllerStub{calls: make(chan toolCall, 8)}
	f := newToolRouteServer(t, &config.Config{MultiUser: true}, stub, newToolFetchClient(upstream.Client().Transport))

	cases := map[string]struct {
		body string
		code int
		want string
	}{
		"plain http":           {`{"url":"http://example.com/rg"}`, http.StatusBadRequest, "invalid_url"},
		"userinfo":             {`{"url":"https://user:pw@example.com/rg"}`, http.StatusBadRequest, "invalid_url"},
		"no host":              {`{"url":"https:///rg"}`, http.StatusBadRequest, "invalid_url"},
		"no usable name":       {`{"url":"` + upstream.URL + `/"}`, http.StatusBadRequest, "invalid_name"},
		"dot-file name":        {`{"url":"` + upstream.URL + `/rg","name":".bashrc"}`, http.StatusBadRequest, "invalid_name"},
		"slash in name":        {`{"url":"` + upstream.URL + `/rg","name":"../rg"}`, http.StatusBadRequest, "invalid_name"},
		"redirect to http":     {`{"url":"` + upstream.URL + `/to-http"}`, http.StatusBadGateway, "fetch_failed"},
		"upstream 404":         {`{"url":"` + upstream.URL + `/missing"}`, http.StatusBadGateway, "fetch_failed"},
		"unknown request keys": {`{"url":"` + upstream.URL + `/rg","mode":493}`, http.StatusBadRequest, "invalid_request"},
	}
	for name, tc := range cases {
		response := f.toolRequest(toolFetch(tc.body), "editor")
		var body map[string]string
		_ = json.Unmarshal(response.Body.Bytes(), &body)
		if response.Code != tc.code || body["code"] != tc.want {
			t.Errorf("%s: %d %s, want %d %s", name, response.Code, response.Body.String(), tc.code, tc.want)
		}
	}
	if len(stub.calls) != 0 {
		t.Fatalf("refused fetches reached the controller: %d calls", len(stub.calls))
	}

	// An https-to-https redirect is followed.
	if response := f.toolRequest(toolFetch(`{"url":"`+upstream.URL+`/to-https","name":"tool"}`), "editor"); response.Code != http.StatusCreated {
		t.Fatalf("https redirect = %d %s", response.Code, response.Body.String())
	}
	if call := <-stub.calls; call.name != "tool" || call.content != "ok" {
		t.Fatalf("redirected fetch call = %+v", call)
	}
}

func TestToolRoutesMapErrorsAndRequireMultiUser(t *testing.T) {
	single := newToolRouteServer(t, &config.Config{}, toolControllerStub{calls: make(chan toolCall, 1)}, nil)
	if response := single.toolRequest(httptest.NewRequest(http.MethodGet, "/api/me/tools", nil), "editor"); response.Code != http.StatusConflict {
		t.Fatalf("single-user list = %d, want 409", response.Code)
	}

	cases := map[error]struct {
		code int
		want string
	}{
		accounts.ErrToolTooLarge: {http.StatusRequestEntityTooLarge, "tool_too_large"},
		accounts.ErrToolMissing:  {http.StatusNotFound, "tool_not_found"},
		accounts.ErrToolExists:   {http.StatusConflict, "tool_exists"},
		accounts.ErrProvisioning: {http.StatusConflict, "account_not_ready"},
		accounts.ErrToolSource:   {http.StatusBadRequest, "upload_failed"},
		accounts.ErrToolInvalid:  {http.StatusBadRequest, "invalid_tool"},
		io.ErrUnexpectedEOF:      {http.StatusInternalServerError, ""},
	}
	for err, tc := range cases {
		f := newToolRouteServer(t, &config.Config{MultiUser: true}, toolControllerStub{calls: make(chan toolCall, 1), err: err}, nil)
		response := f.toolRequest(toolUpload(t, "rg", "rg", "x"), "editor")
		var body map[string]string
		_ = json.Unmarshal(response.Body.Bytes(), &body)
		if response.Code != tc.code || body["code"] != tc.want {
			t.Errorf("%v: %d %s, want %d %s", err, response.Code, response.Body.String(), tc.code, tc.want)
		}
	}

	f := newToolRouteServer(t, &config.Config{MultiUser: true}, toolControllerStub{calls: make(chan toolCall, 1)}, nil)
	for name, request := range map[string]*http.Request{
		"not multipart": httptest.NewRequest(http.MethodPost, "/api/me/tools", strings.NewReader("x")),
		"bad name":      toolUpload(t, ".profile", "x", "x"),
	} {
		if response := f.toolRequest(request, "editor"); response.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, response.Code, response.Body.String())
		}
	}
}
