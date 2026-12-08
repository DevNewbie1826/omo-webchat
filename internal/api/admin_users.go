package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

// UserAccounts is the multi-user account side of admin user management. It is
// nil in password-only mode, where users own no OS account.
type UserAccounts interface {
	DisableUser(ctx context.Context, userID string) error
	EnableUser(ctx context.Context, userID string) error
	DeleteUser(ctx context.Context, userID string) error
}

type adminUserView struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Email       string     `json:"email"`
	Verified    bool       `json:"verified"`
	Admin       bool       `json:"admin"`
	Disabled    bool       `json:"disabled"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	OSAccount   string     `json:"osAccount"`
}

type adminPatchBody struct {
	Admin    *bool `json:"admin"`
	Disabled *bool `json:"disabled"`
}

type adminDeleteBody struct {
	TransferTo       map[string]string `json:"transferTo"`
	Orphan           *bool             `json:"orphan"`
	TakeoverToOwners bool              `json:"takeoverToOwners"`
}

func adminUserViews(users []identity.User, accounts map[string]string) []adminUserView {
	views := make([]adminUserView, 0, len(users))
	for _, user := range users {
		view := adminUserView{
			ID: user.ID, Name: user.DisplayName, Email: user.Email, Verified: user.EmailVerified,
			Admin: user.Admin, Disabled: user.Disabled, OSAccount: accounts[user.ID],
		}
		if !user.LastLoginAt.IsZero() {
			lastLogin := user.LastLoginAt
			view.LastLoginAt = &lastLogin
		}
		views = append(views, view)
	}
	return views
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, _ *http.Request) {
	accounts := make(map[string]string)
	for _, account := range s.identities.Accounts() {
		accounts[account.UserID] = account.Username
	}
	writeJSON(w, http.StatusOK, adminUserViews(s.identities.Users(), accounts))
}

func (s *Server) handleAdminPatchUser(w http.ResponseWriter, r *http.Request) {
	var body adminPatchBody
	if err := decodeJSON(r, &body); err != nil || (body.Admin == nil && body.Disabled == nil) {
		s.writeAdminError(w, identity.ErrInvalid)
		return
	}
	principal, _ := auth.PrincipalFrom(r.Context())
	userID := r.PathValue("id")
	user, err := s.identities.AdminUpdateUser(identity.AdminUserPatch{
		ActorID: principal.UserID, UserID: userID, Admin: body.Admin, Disabled: body.Disabled,
	})
	if err != nil {
		s.writeAdminError(w, err)
		return
	}
	if body.Disabled != nil {
		if *body.Disabled {
			if err := s.disableAccount(r.Context(), userID); err != nil {
				s.logger.Error("disabling a user account", "user", userID, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
				return
			}
		} else if err := s.enableAccount(r.Context(), userID); err != nil {
			s.logger.Error("enabling a user account", "user", userID, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
			return
		}
	}
	accounts := make(map[string]string)
	if account, ok := s.identities.Account(userID); ok {
		accounts[userID] = account.Username
	}
	writeJSON(w, http.StatusOK, adminUserViews([]identity.User{user}, accounts)[0])
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	var body adminDeleteBody
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		s.writeAdminError(w, identity.ErrInvalid)
		return
	}
	userID := r.PathValue("id")
	principal, _ := auth.PrincipalFrom(r.Context())
	orphan := body.Orphan != nil && *body.Orphan
	deletionRequest := identity.AdminUserDeletion{
		ActorID: principal.UserID, UserID: userID, TransferTo: body.TransferTo, Orphan: orphan,
	}
	if chatIDs := s.adminOwnedChatIDs(userID); len(chatIDs) > 0 {
		if !body.TakeoverToOwners || s.cfg == nil || !s.cfg.MultiUser {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "the user runs chats in shared projects", "code": "owns_chats", "chatIds": chatIDs,
			})
			return
		}
		if err := s.identities.ValidateAdminDeleteUser(deletionRequest); err != nil {
			s.writeAdminError(w, err)
			return
		}
		for _, chatID := range chatIDs {
			chat, err := s.cursors.GetChat(chatID)
			if err != nil {
				s.writeStoreError(w, err)
				return
			}
			ownerID := s.firstRemainingProjectOwner(userID, chat.WorkspaceID)
			if ownerID == "" {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error": "the project has no remaining owner for chat takeover", "code": "owns_chats", "chatIds": chatIDs,
				})
				return
			}
			if _, err := s.takeoverChat(r.Context(), ownerID, chatID); err != nil {
				if s.writeTakeoverError(w, err) {
					return
				}
				s.logger.Error("taking over chat before user deletion", "user", userID, "chatId", chatID, "owner", ownerID, "err", err)
				writeError(w, http.StatusInternalServerError, "internal server error")
				return
			}
		}
	}
	deletion, err := s.identities.AdminDeleteUser(deletionRequest)
	if err != nil {
		s.writeAdminError(w, err)
		return
	}
	s.sessions.RevokeUser(userID)
	if err := s.deleteAccount(r.Context(), userID); err != nil {
		s.logger.Error("deleting a user account", "user", userID, "projects", deletion.ProjectIDs, "teams", deletion.TeamIDs, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) firstRemainingProjectOwner(deletingUserID, projectID string) string {
	users := s.identities.Users()
	sort.Slice(users, func(i, j int) bool { return users[i].ID < users[j].ID })
	for _, user := range users {
		account, hasAccount := s.identities.Account(user.ID)
		if user.ID != deletingUserID && !user.Disabled && hasAccount && !account.Deleted && !account.Locked &&
			s.authorizer.ProjectRole(user.ID, projectID) >= identity.RoleOwner {
			return user.ID
		}
	}
	return ""
}

func (s *Server) adminOwnedChatIDs(userID string) []string {
	if s.cursors == nil || s.authorizer == nil {
		return nil
	}
	chatIDs := make([]string, 0)
	for _, workspace := range s.cursors.ListWorkspaces() {
		others := s.authorizer.ProjectMemberCount(workspace.ID)
		if s.authorizer.ProjectRole(userID, workspace.ID) != identity.RoleNone {
			others--
		}
		if others <= 0 {
			continue
		}
		for _, chat := range s.cursors.ListChatsRaw(workspace.ID) {
			if engines.ChatOwner(chat) == userID {
				chatIDs = append(chatIDs, chat.ID)
			}
		}
	}
	sort.Strings(chatIDs)
	return chatIDs
}

func (s *Server) disableAccount(ctx context.Context, userID string) error {
	s.sessions.RevokeUser(userID)
	if s.userAccounts == nil {
		return nil
	}
	return s.userAccounts.DisableUser(ctx, userID)
}

func (s *Server) enableAccount(ctx context.Context, userID string) error {
	if s.userAccounts == nil {
		return nil
	}
	return s.userAccounts.EnableUser(ctx, userID)
}

func (s *Server) deleteAccount(ctx context.Context, userID string) error {
	if s.userAccounts == nil {
		return nil
	}
	return s.userAccounts.DeleteUser(ctx, userID)
}

func (s *Server) writeAdminError(w http.ResponseWriter, err error) {
	var lastOwner *identity.LastProjectOwnerError
	switch {
	case errors.Is(err, identity.ErrForbidden):
		writeForbidden(w)
	case errors.Is(err, identity.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, identity.ErrLastAdmin):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "last enabled admin", "code": "last_admin"})
	case errors.Is(err, identity.ErrProtectedUser):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the local admin cannot be deleted", "code": "protected_user"})
	case errors.As(err, &lastOwner):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "the user is the last owner of a project", "code": "last_owner", "projectIds": lastOwner.ProjectIDs,
		})
	case errors.Is(err, identity.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid admin request", "code": "malformed_input"})
	default:
		s.logger.Error("admin user operation failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	}
}
