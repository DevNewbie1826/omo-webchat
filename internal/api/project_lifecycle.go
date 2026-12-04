package api

import (
	"context"
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
)

type projectLifecycle interface {
	Created(context.Context, cursorstore.Workspace) error
	Deleted(context.Context, cursorstore.Workspace) error
	Retry(context.Context, cursorstore.Workspace) error
	BeforeOpen(context.Context, string, string) (bool, error)
	Startup(context.Context) error
	MembersChanged(string)
	TeamMembersChanged(string)
}

type noopProjectLifecycle struct{}

func (noopProjectLifecycle) Created(context.Context, cursorstore.Workspace) error { return nil }
func (noopProjectLifecycle) Deleted(context.Context, cursorstore.Workspace) error { return nil }
func (noopProjectLifecycle) Retry(context.Context, cursorstore.Workspace) error   { return nil }
func (noopProjectLifecycle) BeforeOpen(context.Context, string, string) (bool, error) {
	return true, nil
}
func (noopProjectLifecycle) Startup(context.Context) error { return nil }
func (noopProjectLifecycle) MembersChanged(string)         {}
func (noopProjectLifecycle) TeamMembersChanged(string)     {}

func (s *Server) blockUntilProjectReady(w http.ResponseWriter, projectID string) bool {
	if s.projectReady(projectID) {
		return false
	}
	s.writeProjectProvisioning(w)
	return true
}

func (s *Server) requireReadyProject(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.blockUntilProjectReady(w, projectFrom(r.Context()).workspace.ID) {
			return
		}
		handler(w, r)
	}
}
