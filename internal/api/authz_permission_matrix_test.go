package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPermissionMatrix(t *testing.T) {
	everyone := [5]int{reached, reached, reached, reached, reached}
	admins := [5]int{reached, forbidden, forbidden, forbidden, forbidden}
	followers := [5]int{reached, reached, reached, reached, missing}
	editors := [5]int{reached, reached, reached, forbidden, missing}
	owners := [5]int{reached, reached, forbidden, forbidden, missing}
	matrix := map[string][5]int{
		"POST /api/login":                                            everyone,
		"POST /api/logout":                                           everyone,
		"GET /api/auth/methods":                                      everyone,
		"GET /api/auth/oidc/login":                                   everyone,
		"GET /api/auth/oidc/callback":                                everyone,
		"GET /api/auth/check":                                        everyone,
		"GET /api/workspaces":                                        everyone,
		"POST /api/workspaces":                                       everyone,
		"DELETE /api/workspaces/{wsId}":                              owners,
		"PATCH /api/workspaces/{wsId}":                               owners,
		"POST /api/workspaces/{wsId}/provision":                      owners,
		"GET /api/workspaces/{wsId}/sessions":                        followers,
		"POST /api/workspaces/{wsId}/sessions/adopt":                 owners,
		"POST /api/workspaces/{wsId}/sessions/open":                  owners,
		"GET /api/workspaces/{wsId}/members":                         followers,
		"POST /api/workspaces/{wsId}/members":                        owners,
		"PATCH /api/workspaces/{wsId}/members/{principal}":           owners,
		"DELETE /api/workspaces/{wsId}/members/{principal}":          owners,
		"DELETE /api/workspaces/{wsId}/members/me":                   everyone,
		"POST /api/workspaces/{wsId}/owner":                          owners,
		"PATCH /api/workspaces/{wsId}/settings":                      owners,
		"POST /api/workspaces/{wsId}/invites":                        owners,
		"GET /api/workspaces/{wsId}/invites":                         owners,
		"DELETE /api/workspaces/{wsId}/invites/{id}":                 owners,
		"GET /api/invites":                                           everyone,
		"POST /api/invites/{id}/accept":                              everyone,
		"POST /api/invites/{id}/decline":                             everyone,
		"POST /api/invites/redeem":                                   everyone,
		"GET /api/teams":                                             everyone,
		"POST /api/teams":                                            everyone,
		"PATCH /api/teams/{teamId}":                                  everyone,
		"DELETE /api/teams/{teamId}":                                 everyone,
		"GET /api/teams/{teamId}/members":                            everyone,
		"POST /api/teams/{teamId}/members/{userId}":                  everyone,
		"PATCH /api/teams/{teamId}/members/{userId}":                 everyone,
		"DELETE /api/teams/{teamId}/members/{userId}":                everyone,
		"DELETE /api/teams/{teamId}/members/me":                      everyone,
		"POST /api/teams/{teamId}/invites":                           everyone,
		"GET /api/teams/{teamId}/invites":                            everyone,
		"DELETE /api/teams/{teamId}/invites/{id}":                    everyone,
		"POST /api/workspaces/{wsId}/teams":                          owners,
		"PATCH /api/workspaces/{wsId}/teams/{teamId}":                owners,
		"DELETE /api/workspaces/{wsId}/teams/{teamId}":               owners,
		"POST /api/workspaces/{wsId}/chats":                          editors,
		"DELETE /api/workspaces/{wsId}/chats/{chatId}":               owners,
		"PATCH /api/workspaces/{wsId}/chats/{chatId}":                editors,
		"POST /api/workspaces/{wsId}/chats/{chatId}/takeover":        owners,
		"POST /api/workspaces/{wsId}/chats/{chatId}/touch":           {reached, reached, reached, noop, missing},
		"GET /api/workspaces/{wsId}/chats/{chatId}/activity":         followers,
		"GET /api/workspaces/{wsId}/chats/{chatId}/history":          followers,
		"GET /api/workspaces/{wsId}/chats/{chatId}/tasks":            followers,
		"GET /api/workspaces/{wsId}/chats/{chatId}/dag-runs":         followers,
		"GET /api/workspaces/{wsId}/chats/{chatId}/dag-runs/{runId}": followers,
		"GET /api/workspaces/{wsId}/chats/{chatId}/goal":             followers,
		"GET /api/workspaces/{wsId}/chats/{chatId}/media":            followers,
		"POST /api/workspaces/{wsId}/chats/{chatId}/upload":          editors,
		"GET /api/workspaces/{wsId}/fs/browse":                       editors,
		"GET /api/workspaces/{wsId}/fs/list":                         editors,
		"GET /api/workspaces/{wsId}/fs/download":                     editors,
		"GET /api/workspaces/{wsId}/fs/read":                         editors,
		"GET /api/workspaces/{wsId}/fs/search":                       editors,
		"POST /api/workspaces/{wsId}/fs/write":                       editors,
		"POST /api/workspaces/{wsId}/fs/mkdir":                       editors,
		"GET /api/admin/users":                                       admins,
		"PATCH /api/admin/users/{id}":                                admins,
		"DELETE /api/admin/users/{id}":                               admins,
		"GET /api/me/providers":                                      everyone,
		"POST /api/me/providers/{provider}/login":                    everyone,
		"POST /api/me/providers/{provider}/api-key":                  everyone,
		"DELETE /api/me/providers/{provider}":                        everyone,
		"GET /api/me/ssh-keys":                                       everyone,
		"POST /api/me/ssh-keys/generate":                             everyone,
		"POST /api/me/ssh-keys/import":                               everyone,
		"DELETE /api/me/ssh-keys/{name}":                             everyone,
		"GET /api/me/tools":                                          everyone,
		"POST /api/me/tools":                                         everyone,
		"POST /api/me/tools/fetch":                                   everyone,
		"DELETE /api/me/tools/{name}":                                everyone,
		"POST /api/me/provider-login/cancel":                         everyone,
		"GET /api/providers":                                         everyone,
		"GET /api/sessions/live":                                     everyone,
		"GET /api/v2/ws":                                             everyone,
		"GET /api/fs/browse":                                         everyone,
		"GET /api/fs/list":                                           admins,
		"GET /api/fs/download":                                       admins,
		"GET /api/fs/read":                                           admins,
		"GET /api/fs/search":                                         admins,
		"POST /api/fs/write":                                         admins,
		"POST /api/fs/mkdir":                                         everyone,
		"GET /api/resources/{scope}/{kind}":                          everyone,
		"POST /api/resources/{scope}/{kind}":                         everyone,
		"DELETE /api/resources/{scope}/{kind}/{name}":                everyone,
		"PATCH /api/resources/{scope}/{kind}/{name}":                 everyone,
		"GET /api/layout":                                            everyone,
		"PUT /api/layout":                                            everyone,
		"GET /api/system/stats":                                      admins,
		"POST /api/system/update":                                    admins,
		"POST /api/system/engine/restart":                            admins,
		"GET /api/system/engine/restart/{jobId}":                     admins,
	}

	f := newAuthzFixture(t)
	routes := f.server.routes()
	var hit string
	stubbed := make([]route, len(routes))
	for i, rt := range routes {
		key := rt.method + " " + rt.pattern
		rt.handler = func(w http.ResponseWriter, _ *http.Request) {
			hit = key
			w.WriteHeader(reached)
		}
		stubbed[i] = rt
	}
	handler := f.server.serve(stubbed)
	paths := strings.NewReplacer("{wsId}", "ws-matrix", "{chatId}", "chat-owned", "{runId}", "run-1")

	covered := make(map[string]bool, len(matrix))
	for _, rt := range routes {
		key := rt.method + " " + rt.pattern
		want, listed := matrix[key]
		if !listed {
			t.Errorf("route %s has no permission matrix row", key)
			continue
		}
		covered[key] = true
		for column, userID := range matrixUsers {
			hit = ""
			rec := serveAs(handler, f.tokens[userID], httptest.NewRequest(rt.method, paths.Replace(rt.pattern), nil))
			label := key + " as " + userID
			if rec.Code != want[column] {
				t.Errorf("%s: status %d, want %d (%s)", label, rec.Code, want[column], rec.Body.String())
			}
			if ranHandler := hit == key; ranHandler != (want[column] == reached) {
				t.Errorf("%s: handler ran = %v, want %v", label, ranHandler, want[column] == reached)
			}
			assertDenialBody(t, label, rec)
		}
	}
	for key := range matrix {
		if !covered[key] {
			t.Errorf("matrix row %s matches no declared route", key)
		}
	}

	hit = ""
	own := serveAs(handler, f.tokens["editor"], httptest.NewRequest(http.MethodDelete, "/api/workspaces/ws-matrix/chats/chat-editor", nil))
	if own.Code != reached || hit != "DELETE /api/workspaces/{wsId}/chats/{chatId}" {
		t.Errorf("editor deleting own chat: status %d, handler hit %q", own.Code, hit)
	}
}
