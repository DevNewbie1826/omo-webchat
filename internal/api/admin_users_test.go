package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lxzan/gws"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type adminUserListEntry struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Email       string     `json:"email"`
	Verified    bool       `json:"verified"`
	Admin       bool       `json:"admin"`
	Disabled    bool       `json:"disabled"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	OSAccount   string     `json:"osAccount"`
}

func adminRequest(handler http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, path, nil)
	} else {
		request = httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
	}
	return serveAs(handler, token, request)
}

func TestAdminUserRoutesAreAdminOnly(t *testing.T) {
	f := newAuthzFixture(t)
	handler := f.server.Handler()
	cases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/admin/users", ""},
		{http.MethodPatch, "/api/admin/users/editor", `{"disabled":true}`},
		{http.MethodDelete, "/api/admin/users/editor", `{}`},
	}
	for _, tc := range cases {
		for _, userID := range []string{"owner", "editor", "follower", "outsider"} {
			response := adminRequest(handler, f.tokens[userID], tc.method, tc.path, tc.body)
			label := tc.method + " " + tc.path + " as " + userID
			if response.Code != http.StatusForbidden {
				t.Errorf("%s = %d %s, want 403", label, response.Code, response.Body.String())
				continue
			}
			assertDenialBody(t, label, response)
		}
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodGet, "/api/admin/users", ""); response.Code != http.StatusOK {
		t.Fatalf("admin list = %d %s, want 200", response.Code, response.Body.String())
	}
}

func TestAdminUserListShape(t *testing.T) {
	f := newAuthzFixture(t)
	if err := f.identities.PutUser(identity.User{
		ID: "editor", DisplayName: "Ed Itor", Email: "ed@example.com", EmailVerified: true,
	}); err != nil {
		t.Fatal(err)
	}
	uidRange, err := identity.NewUIDRange(20000, 59999)
	if err != nil {
		t.Fatal(err)
	}
	account, err := f.identities.ReserveAccount(identity.AccountAllocation{
		UserID: "editor", Username: "omo-u-editor", Home: "/home/omo-u-editor",
	}, uidRange)
	if err != nil {
		t.Fatal(err)
	}
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodGet, "/api/admin/users", "")
	if response.Code != http.StatusOK {
		t.Fatalf("admin list = %d %s, want 200", response.Code, response.Body.String())
	}
	var users []adminUserListEntry
	if err := json.Unmarshal(response.Body.Bytes(), &users); err != nil {
		t.Fatal(err)
	}
	byID := map[string]adminUserListEntry{}
	for _, user := range users {
		byID[user.ID] = user
	}
	admin, ok := byID["admin"]
	if !ok || !admin.Admin {
		t.Fatalf("admin entry = %+v, want admin=true", admin)
	}
	editor, ok := byID["editor"]
	if !ok {
		t.Fatalf("editor entry missing from %s", response.Body.String())
	}
	if editor.Name != "Ed Itor" || editor.Email != "ed@example.com" || !editor.Verified || editor.OSAccount != account.Username {
		t.Fatalf("editor entry = %+v, want name/email/verified/osAccount %q", editor, account.Username)
	}
}

func TestAdminDisableRevokesTheTokenAndClosesTheSocket(t *testing.T) {
	f := newWSAuthzFixture(t)
	editor, frames := f.connect(t, "editor")
	_ = editor
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodPatch,
		"/api/admin/users/editor", `{"disabled":true}`)
	if response.Code != http.StatusOK {
		t.Fatalf("disable = %d %s, want 200", response.Code, response.Body.String())
	}
	var updated adminUserListEntry
	if err := json.Unmarshal(response.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if !updated.Disabled || updated.Admin {
		t.Fatalf("disable response = %+v, want disabled non-admin", updated)
	}
	check := adminRequest(f.server.Handler(), f.tokens["editor"], http.MethodGet, "/api/auth/check", "")
	if check.Code != http.StatusUnauthorized {
		t.Fatalf("disabled token on /api/auth/check = %d %s, want 401", check.Code, check.Body.String())
	}
	select {
	case <-frames.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("disabled user's socket stayed open")
	}
	var closeErr *gws.CloseError
	if !errors.As(frames.closeErr, &closeErr) || closeErr.Code != 4401 {
		t.Fatalf("disabled user close = %v, want code 4401", frames.closeErr)
	}
	user, ok := f.identities.User("editor")
	if !ok || !user.Disabled {
		t.Fatalf("stored editor = %+v, exists %v, want disabled", user, ok)
	}
	_ = editor

	reenable := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodPatch,
		"/api/admin/users/editor", `{"disabled":false}`)
	if reenable.Code != http.StatusOK {
		t.Fatalf("re-enable = %d %s, want 200", reenable.Code, reenable.Body.String())
	}
	user, _ = f.identities.User("editor")
	if user.Disabled {
		t.Fatal("re-enabled user is still disabled")
	}
}

func TestAdminPatchProtectsTheLastEnabledAdmin(t *testing.T) {
	f := newAuthzFixture(t)
	handler := f.server.Handler()
	if response := adminRequest(handler, f.tokens["admin"], http.MethodPatch, "/api/admin/users/missing", `{"admin":true}`); response.Code != http.StatusNotFound {
		t.Fatalf("patch unknown user = %d %s, want 404", response.Code, response.Body.String())
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodPatch, "/api/admin/users/editor", `{}`); response.Code != http.StatusBadRequest {
		t.Fatalf("patch without fields = %d %s, want 400", response.Code, response.Body.String())
	}
	for _, body := range []string{`{"admin":false}`, `{"disabled":true}`, `{"admin":false,"disabled":true}`} {
		response := adminRequest(handler, f.tokens["admin"], http.MethodPatch, "/api/admin/users/admin", body)
		if response.Code != http.StatusConflict {
			t.Fatalf("demote sole admin with %s = %d %s, want 409", body, response.Code, response.Body.String())
		}
		var denied map[string]string
		if err := json.Unmarshal(response.Body.Bytes(), &denied); err != nil || denied["code"] != "last_admin" {
			t.Fatalf("sole admin denial with %s = %s (err %v), want code last_admin", body, response.Body.String(), err)
		}
	}
	user, _ := f.identities.User("admin")
	if !user.Admin || user.Disabled {
		t.Fatalf("sole admin after refusals = %+v, want unchanged enabled admin", user)
	}
	if err := f.identities.PutUser(identity.User{ID: "second-admin", Admin: true}); err != nil {
		t.Fatal(err)
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodPatch, "/api/admin/users/admin", `{"admin":false}`); response.Code != http.StatusOK {
		t.Fatalf("demote with another admin = %d %s, want 200", response.Code, response.Body.String())
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodPatch, "/api/admin/users/admin", `{"admin":true}`); response.Code != http.StatusForbidden {
		t.Fatalf("demoted admin re-promoting itself = %d %s, want 403", response.Code, response.Body.String())
	}
}

func addDeletableOwner(t *testing.T, f authzFixture) (string, string) {
	t.Helper()
	workspace, err := f.cursors.GetWorkspace("ws-other")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.cursors.SaveWorkspace(cursorstore.Workspace{ID: "ws-del", Name: "Deletable", Path: workspace.Path}); err != nil {
		t.Fatal(err)
	}
	const userID = "deletable"
	if err := f.identities.PutUser(identity.User{ID: userID, DisplayName: "Deletable"}); err != nil {
		t.Fatal(err)
	}
	if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-del", Principal: "user:" + userID, Role: identity.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	return userID, "ws-del"
}

func TestAdminDeleteBlocksTheLastProjectOwner(t *testing.T) {
	f := newAuthzFixture(t)
	userID, projectID := addDeletableOwner(t, f)
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodDelete, "/api/admin/users/"+userID, `{}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("delete last owner = %d %s, want 409", response.Code, response.Body.String())
	}
	var conflict struct {
		Code       string   `json:"code"`
		ProjectIDs []string `json:"projectIds"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &conflict); err != nil || conflict.Code != "last_owner" {
		t.Fatalf("last owner conflict = %s (err %v), want code last_owner", response.Body.String(), err)
	}
	if len(conflict.ProjectIDs) != 1 || conflict.ProjectIDs[0] != projectID {
		t.Fatalf("last owner project ids = %v, want [%s]", conflict.ProjectIDs, projectID)
	}
	if _, ok := f.identities.User(userID); !ok {
		t.Fatal("blocked delete removed the user")
	}
	if grant, ok := f.identities.Grant(projectID, "user:"+userID); !ok || grant.Role != identity.RoleOwner {
		t.Fatalf("owner grant after blocked delete = %+v, exists %v", grant, ok)
	}
}

func TestAdminDeleteOrphanDropsTheOwnerGrant(t *testing.T) {
	f := newAuthzFixture(t)
	userID, projectID := addDeletableOwner(t, f)
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodDelete, "/api/admin/users/"+userID, `{"orphan":true}`)
	if response.Code != http.StatusNoContent {
		t.Fatalf("delete with orphan = %d %s, want 204", response.Code, response.Body.String())
	}
	if _, ok := f.identities.Grant(projectID, "user:"+userID); ok {
		t.Fatal("orphan delete kept the owner grant")
	}
	user, ok := f.identities.User(userID)
	if !ok || !user.Disabled {
		t.Fatalf("deleted user = %+v, exists %v, want a disabled former member", user, ok)
	}
}

func TestAdminDeleteTransfersProjectOwnership(t *testing.T) {
	f := newAuthzFixture(t)
	userID, projectID := addDeletableOwner(t, f)
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodDelete, "/api/admin/users/"+userID,
		`{"transferTo":{"`+projectID+`":"follower"}}`)
	if response.Code != http.StatusNoContent {
		t.Fatalf("delete with transferTo = %d %s, want 204", response.Code, response.Body.String())
	}
	grant, ok := f.identities.Grant(projectID, "user:follower")
	if !ok || grant.Role != identity.RoleOwner {
		t.Fatalf("transfer target grant = %+v, exists %v, want owner", grant, ok)
	}
	if _, ok := f.identities.Grant(projectID, "user:"+userID); ok {
		t.Fatal("transfer kept the deleted user's grant")
	}
	if response := adminRequest(f.server.Handler(), f.tokens["follower"], http.MethodGet, "/api/workspaces", ""); response.Code != http.StatusOK {
		t.Fatalf("transfer target workspace list = %d", response.Code)
	}
}

func TestAdminDeleteUnknownAndInvalid(t *testing.T) {
	f := newAuthzFixture(t)
	userID, projectID := addDeletableOwner(t, f)
	handler := f.server.Handler()
	if response := adminRequest(handler, f.tokens["admin"], http.MethodDelete, "/api/admin/users/missing", `{}`); response.Code != http.StatusNotFound {
		t.Fatalf("delete unknown user = %d %s, want 404", response.Code, response.Body.String())
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodDelete, "/api/admin/users/"+userID,
		`{"transferTo":{"ws-other":"editor"}}`); response.Code != http.StatusBadRequest {
		t.Fatalf("transfer of a project the user does not own = %d %s, want 400", response.Code, response.Body.String())
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodDelete, "/api/admin/users/"+userID,
		`{"transferTo":{"`+projectID+`":"missing"}}`); response.Code != http.StatusBadRequest {
		t.Fatalf("transfer to an unknown user = %d %s, want 400", response.Code, response.Body.String())
	}
}

func TestAdminDeleteTransfersTeamOwnershipAndRevokesSentInvites(t *testing.T) {
	f := newAuthzFixture(t)
	userID, projectID := addDeletableOwner(t, f)
	if err := f.identities.PutTeam(identity.Team{
		ID: "team-qa", Name: "QA", OwnerID: userID, Members: map[string]identity.TeamRole{userID: identity.TeamManager},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.identities.PutGrant(identity.Grant{ProjectID: "ws-other", Principal: "team:team-qa", Role: identity.RoleEditor}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.identities.CreateInvite(identity.InviteRequest{
		TargetKind: identity.InviteKindProject, TargetID: projectID, InvitedBy: userID,
		Role: identity.RoleFollower, Email: "new@example.com",
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodDelete, "/api/admin/users/"+userID, `{"orphan":true}`)
	if response.Code != http.StatusNoContent {
		t.Fatalf("delete team owner = %d %s, want 204", response.Code, response.Body.String())
	}
	team, ok := f.identities.Team("team-qa")
	if !ok || team.OwnerID != "admin" {
		t.Fatalf("team after delete = %+v, exists %v, want admin owner", team, ok)
	}
	if _, member := team.Members[userID]; member {
		t.Fatal("deleted user remains a team member")
	}
	if team.Members["admin"] != identity.TeamManager {
		t.Fatalf("admin team role = %q, want manager", team.Members["admin"])
	}
	invites := f.identities.InvitesForTarget(identity.InviteKindProject, projectID, time.Now())
	if len(invites) != 0 {
		t.Fatalf("pending invites after delete = %+v, want none", invites)
	}
	if _, granted := f.identities.Grant("ws-other", "team:team-qa"); !granted {
		t.Fatal("team grant was removed by deleting a member")
	}
}

func TestAdminDeleteBlocksChatsTheUserRuns(t *testing.T) {
	f := newAuthzFixture(t)
	handler := f.server.Handler()
	response := adminRequest(handler, f.tokens["admin"], http.MethodDelete, "/api/admin/users/editor", `{}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("delete a chat owner = %d %s, want 409", response.Code, response.Body.String())
	}
	var conflict struct {
		Code    string   `json:"code"`
		ChatIDs []string `json:"chatIds"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &conflict); err != nil || conflict.Code != "owns_chats" {
		t.Fatalf("chat owner conflict = %s (err %v), want code owns_chats", response.Body.String(), err)
	}
	if len(conflict.ChatIDs) != 1 || conflict.ChatIDs[0] != "chat-editor" {
		t.Fatalf("chat owner ids = %v, want [chat-editor]", conflict.ChatIDs)
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodDelete, "/api/admin/users/editor",
		`{"takeoverToOwners":true}`); response.Code != http.StatusConflict {
		t.Fatalf("delete with the unimplemented takeover = %d %s, want the same 409", response.Code, response.Body.String())
	}
	if _, ok := f.identities.User("editor"); !ok {
		t.Fatal("blocked delete removed the user")
	}
}

func TestAdminDeleteSucceedsForAnUnencumberedUser(t *testing.T) {
	f := newAuthzFixture(t)
	if response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodDelete, "/api/admin/users/outsider", `{}`); response.Code != http.StatusNoContent {
		t.Fatalf("delete outsider = %d %s, want 204", response.Code, response.Body.String())
	}
	user, ok := f.identities.User("outsider")
	if !ok || !user.Disabled {
		t.Fatalf("deleted outsider = %+v, exists %v, want disabled", user, ok)
	}
}

type recordingUserAccounts struct {
	disabled []string
	enabled  []string
	deleted  []string
	failOn   string
}

func (r *recordingUserAccounts) DisableUser(_ context.Context, userID string) error {
	r.disabled = append(r.disabled, userID)
	return r.err(userID)
}

func (r *recordingUserAccounts) EnableUser(_ context.Context, userID string) error {
	r.enabled = append(r.enabled, userID)
	return r.err(userID)
}

func (r *recordingUserAccounts) DeleteUser(_ context.Context, userID string) error {
	r.deleted = append(r.deleted, userID)
	return r.err(userID)
}

func (r *recordingUserAccounts) err(userID string) error {
	if userID == r.failOn {
		return errors.New("account hook unavailable")
	}
	return nil
}

func TestAdminUserManagementCallsTheAccountHook(t *testing.T) {
	f := newAuthzFixture(t)
	hook := &recordingUserAccounts{}
	f.server.userAccounts = hook
	handler := f.server.Handler()
	if response := adminRequest(handler, f.tokens["admin"], http.MethodPatch, "/api/admin/users/editor", `{"disabled":true}`); response.Code != http.StatusOK {
		t.Fatalf("disable = %d %s", response.Code, response.Body.String())
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodPatch, "/api/admin/users/editor", `{"disabled":false}`); response.Code != http.StatusOK {
		t.Fatalf("enable = %d %s", response.Code, response.Body.String())
	}
	if response := adminRequest(handler, f.tokens["admin"], http.MethodDelete, "/api/admin/users/outsider", `{}`); response.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", response.Code, response.Body.String())
	}
	if len(hook.disabled) != 1 || hook.disabled[0] != "editor" {
		t.Fatalf("disabled hook calls = %v, want [editor]", hook.disabled)
	}
	if len(hook.enabled) != 1 || hook.enabled[0] != "editor" {
		t.Fatalf("enabled hook calls = %v, want [editor]", hook.enabled)
	}
	if len(hook.deleted) != 1 || hook.deleted[0] != "outsider" {
		t.Fatalf("deleted hook calls = %v, want [outsider]", hook.deleted)
	}
}

func TestAdminDisableReportsAFailingAccountHook(t *testing.T) {
	f := newAuthzFixture(t)
	hook := &recordingUserAccounts{failOn: "editor"}
	f.server.userAccounts = hook
	response := adminRequest(f.server.Handler(), f.tokens["admin"], http.MethodPatch, "/api/admin/users/editor", `{"disabled":true}`)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("disable with a failing account hook = %d %s, want 500", response.Code, response.Body.String())
	}
	user, _ := f.identities.User("editor")
	if !user.Disabled {
		t.Fatal("identity state rolled back instead of staying fail-closed")
	}
	check := adminRequest(f.server.Handler(), f.tokens["editor"], http.MethodGet, "/api/auth/check", "")
	if check.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token after the failed hook = %d, want 401", check.Code)
	}
}
