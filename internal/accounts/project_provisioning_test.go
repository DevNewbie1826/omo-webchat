package accounts

import (
	"errors"
	"testing"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestProvisioningState_aclFailureIsVisibleAndOwnerRetryCanSucceed(t *testing.T) {
	fixture := newProjectFixture(t, false)
	fixture.supervisor.Fail(privproto.OpApplyACL, errors.New("ACL command failed"))
	awaitProjectState(t, fixture, identity.ProjectProvisioningFailed, func() error {
		return fixture.lifecycle.Created(fixture.ctx, fixture.workspace)
	})
	failed, ok := fixture.identities.ProjectSettings(fixture.workspace.ID)
	if !ok || failed.ProvisioningError == "" {
		t.Fatalf("failed project settings = %+v, %v; want recorded error", failed, ok)
	}

	fixture.supervisor.Fail(privproto.OpApplyACL, nil)
	awaitProjectState(t, fixture, identity.ProjectProvisioningReady, func() error {
		return fixture.lifecycle.Retry(fixture.ctx, fixture.workspace)
	})
}

func awaitProjectState(t *testing.T, fixture projectFixture, want identity.ProjectProvisioningState, start func() error) {
	t.Helper()
	reached := make(chan struct{}, 2)
	fixture.identities.Subscribe(func(change identity.Change) {
		if len(change.ProjectIDs) == 0 || change.ProjectIDs[0] != fixture.workspace.ID {
			return
		}
		settings, ok := fixture.identities.ProjectSettings(fixture.workspace.ID)
		if ok && settings.Provisioning == want {
			reached <- struct{}{}
		}
	})
	if err := start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-time.After(time.Second):
		settings, _ := fixture.identities.ProjectSettings(fixture.workspace.ID)
		t.Fatalf("project provisioning did not reach %s: %+v", want, settings)
	}
}
