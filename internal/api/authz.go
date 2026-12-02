// allow: SIZE_OK - REST and WebSocket authorization stay centralized here per the route-policy contract.
package api

import (
	"context"
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

// REST authorization lives only in this file: every route declares a policy
// and guard is the single place that turns a policy into checks. No access
// and missing records answer the same 404; a visible project with too low a
// role answers 403 code "forbidden".

type policyKind uint8

const (
	policyUnset policyKind = iota
	policyPublic
	policyAuthenticated
	policyAdmin
	policyProject
	policyChat
	policyFollowerTouchNoop
	policyEditorOwnChatOrOwner
)

type policy struct {
	kind    policyKind
	minRole identity.Role
}

var (
	publicPolicy               = policy{kind: policyPublic}
	authenticatedPolicy        = policy{kind: policyAuthenticated}
	adminPolicy                = policy{kind: policyAdmin}
	followerTouchNoopPolicy    = policy{kind: policyFollowerTouchNoop}
	editorOwnChatOrOwnerPolicy = policy{kind: policyEditorOwnChatOrOwner}
)

func projectPolicy(minRole identity.Role) policy {
	return policy{kind: policyProject, minRole: minRole}
}

type route struct {
	method  string
	pattern string
	policy  policy
	handler http.HandlerFunc
}

type projectAccess struct {
	workspace cursorstore.Workspace
	role      identity.Role
}

type projectKey struct{}

type chatKey struct{}

func withProject(ctx context.Context, access projectAccess) context.Context {
	return context.WithValue(ctx, projectKey{}, access)
}

// projectFrom returns the project resolved by a Project or Chat policy.
func projectFrom(ctx context.Context) projectAccess {
	access, _ := ctx.Value(projectKey{}).(projectAccess)
	return access
}

func withChat(ctx context.Context, chat cursorstore.Chat) context.Context {
	return context.WithValue(ctx, chatKey{}, chat)
}

// chatFrom returns the chat resolved by a Chat policy.
func chatFrom(ctx context.Context) cursorstore.Chat {
	chat, _ := ctx.Value(chatKey{}).(cursorstore.Chat)
	return chat
}

func (s *Server) guard(rt route) http.Handler {
	switch rt.policy.kind {
	case policyPublic, policyAuthenticated:
		return rt.handler
	case policyAdmin:
		return s.requireAdmin(rt.handler)
	case policyProject:
		return s.requireProject(rt.policy.minRole, rt.handler)
	case policyChat:
		return s.requireChat(rt.policy.minRole, rt.handler)
	case policyFollowerTouchNoop:
		return s.requireChat(identity.RoleFollower, followerTouchNoop(rt.handler))
	case policyEditorOwnChatOrOwner:
		return s.requireChat(identity.RoleEditor, editorOwnChatOrOwner(rt.handler))
	case policyUnset:
	}
	s.logger.Error("route has no policy; refusing every request", "method", rt.method, "pattern", rt.pattern)
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusInternalServerError, "internal server error")
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if principal, _ := auth.PrincipalFrom(r.Context()); !principal.Admin {
			writeForbidden(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type pickerKey struct{}

func (s *Server) requireProject(minRole identity.Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		access, ok := s.resolveProject(w, r)
		if !ok {
			return
		}
		if access.role < minRole {
			writeForbidden(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(withProject(r.Context(), access)))
	})
}

func (s *Server) requireChat(minRole identity.Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		access, ok := s.resolveProject(w, r)
		if !ok {
			return
		}
		chat, err := s.cursors.GetChat(r.PathValue("chatId"))
		if err != nil || chat.WorkspaceID != access.workspace.ID {
			s.writeStoreError(w, cursorstore.ErrNotFound)
			return
		}
		if access.role < minRole {
			writeForbidden(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(withChat(withProject(r.Context(), access), chat)))
	})
}

// resolveProject writes the 404 itself so a project the caller cannot see is
// indistinguishable from one that does not exist.
func (s *Server) resolveProject(w http.ResponseWriter, r *http.Request) (projectAccess, bool) {
	workspace, err := s.cursors.GetWorkspace(r.PathValue("wsId"))
	if err != nil {
		s.writeStoreError(w, err)
		return projectAccess{}, false
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	role := s.projectRole(principal, workspace.ID)
	if role == identity.RoleNone {
		s.writeStoreError(w, cursorstore.ErrNotFound)
		return projectAccess{}, false
	}
	return projectAccess{workspace: workspace, role: role}, true
}

// projectRole is the caller's role on an existing project; admins are the
// implicit owner of every project, including in password-only mode.
func (s *Server) projectRole(principal auth.Principal, projectID string) identity.Role {
	if principal.Admin {
		return identity.RoleOwner
	}
	if s.authorizer == nil {
		return identity.RoleNone
	}
	return s.authorizer.ProjectRole(principal.UserID, projectID)
}

// wsRole authorizes the WebSocket bridge's chat.create and bound frames. It
// re-resolves the user on every call, so a disabled user or changed grant
// applies to the next frame, and treats a missing project like the REST
// policies do: RoleNone, indistinguishable from no access.
func (s *Server) wsRole(userID, wsID string) identity.Role {
	principal, ok := s.resolvePrincipal(userID)
	if !ok {
		return identity.RoleNone
	}
	if wsID == "" {
		if principal.Admin {
			return identity.RoleOwner
		}
		return identity.RoleNone
	}
	if _, err := s.cursors.GetWorkspace(wsID); err != nil {
		return identity.RoleNone
	}
	return s.projectRole(principal, wsID)
}

func principalFromRequest(r *http.Request) auth.Principal {
	principal, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		return auth.Principal{UserID: "local", Admin: true}
	}
	return principal
}

func followerTouchNoop(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if projectFrom(r.Context()).role == identity.RoleFollower {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func editorOwnChatOrOwner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, _ := auth.PrincipalFrom(r.Context())
		if projectFrom(r.Context()).role == identity.RoleEditor && chatFrom(r.Context()).CreatedBy != principal.UserID {
			writeForbidden(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeForbidden(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "insufficient role", "code": "forbidden"})
}
