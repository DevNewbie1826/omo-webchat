package api

import (
	"context"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
)

type projectLifecycle interface {
	Created(context.Context, cursorstore.Workspace) error
	Deleted(context.Context, cursorstore.Workspace) error
	MembersChanged(string)
	TeamMembersChanged(string)
}

type noopProjectLifecycle struct{}

func (noopProjectLifecycle) Created(context.Context, cursorstore.Workspace) error { return nil }
func (noopProjectLifecycle) Deleted(context.Context, cursorstore.Workspace) error { return nil }
func (noopProjectLifecycle) MembersChanged(string)                                {}
func (noopProjectLifecycle) TeamMembersChanged(string)                            {}
