package accounts

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

const testCloneURL = "git@github.com:org/app.git"

func newCloneFixture(t *testing.T) projectFixture {
	t.Helper()
	fixture := newProjectFixture(t, false)
	if err := fixture.identities.SetProjectPendingClone(fixture.workspace.ID, identity.ProjectClone{URL: testCloneURL, UserID: "owner"}); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func cloneCalls(t *testing.T, fixture projectFixture) []privproto.CloneProjectAsArgs {
	t.Helper()
	var clones []privproto.CloneProjectAsArgs
	for _, call := range fixture.supervisor.Calls() {
		if call.Op != privproto.OpCloneProjectAs {
			continue
		}
		var args privproto.CloneProjectAsArgs
		if err := json.Unmarshal(call.Args, &args); err != nil {
			t.Fatal(err)
		}
		clones = append(clones, args)
	}
	return clones
}

func TestProjectClone_runsAsCreatorThenReappliesProjectACL(t *testing.T) {
	fixture := newCloneFixture(t)
	awaitProjectState(t, fixture, identity.ProjectProvisioningReady, func() error {
		return fixture.lifecycle.Created(fixture.ctx, fixture.workspace)
	})
	account, ok := fixture.identities.Account("owner")
	if !ok {
		t.Fatal("owner has no account")
	}
	clones := cloneCalls(t, fixture)
	if len(clones) != 1 || clones[0] != (privproto.CloneProjectAsArgs{Username: account.Username, URL: testCloneURL, Dst: fixture.workspace.Path}) {
		t.Fatalf("clone calls = %+v", clones)
	}
	calls := fixture.supervisor.Calls()
	cloneIndex, aclAfterClone := -1, false
	for index, call := range calls {
		if call.Op == privproto.OpCloneProjectAs {
			cloneIndex = index
		}
		if cloneIndex >= 0 && index > cloneIndex && call.Op == privproto.OpApplyACL {
			var args privproto.ApplyACLArgs
			if err := json.Unmarshal(call.Args, &args); err != nil {
				t.Fatal(err)
			}
			aclAfterClone = aclAfterClone || args.Path == fixture.workspace.Path && args.Recursive && args.Default
		}
	}
	if !aclAfterClone {
		t.Fatalf("no recursive project ACL after the clone: %+v", calls)
	}
	if settings, _ := fixture.identities.ProjectSettings(fixture.workspace.ID); settings.PendingClone != (identity.ProjectClone{}) {
		t.Fatalf("pending clone survived success: %+v", settings.PendingClone)
	}
}

func TestProjectClone_failureShowsGitErrorAndRetryClonesAgain(t *testing.T) {
	fixture := newCloneFixture(t)
	fixture.supervisor.Fail(privproto.OpCloneProjectAs, errors.New("file worker: exit status 128: Cloning into '.'...\n"+
		"ERROR: Repository not found.\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights"))
	awaitProjectState(t, fixture, identity.ProjectProvisioningFailed, func() error {
		return fixture.lifecycle.Created(fixture.ctx, fixture.workspace)
	})
	settings, _ := fixture.identities.ProjectSettings(fixture.workspace.ID)
	if !strings.Contains(settings.ProvisioningError, "clone "+testCloneURL+": ERROR: Repository not found. fatal: Could not read") ||
		strings.Contains(settings.ProvisioningError, "\n") {
		t.Fatalf("provisioning error = %q", settings.ProvisioningError)
	}
	if settings.PendingClone.URL != testCloneURL {
		t.Fatalf("failed clone dropped the pending clone: %+v", settings)
	}

	fixture.supervisor.Fail(privproto.OpCloneProjectAs, nil)
	awaitProjectState(t, fixture, identity.ProjectProvisioningReady, func() error {
		return fixture.lifecycle.Retry(fixture.ctx, fixture.workspace)
	})
	if clones := cloneCalls(t, fixture); len(clones) != 2 {
		t.Fatalf("retry clone calls = %d, want 2", len(clones))
	}
}

func TestProjectClone_retrySkipsCloneWhenFolderIsNoLongerEmpty(t *testing.T) {
	fixture := newCloneFixture(t)
	fixture.supervisor.Fail(privproto.OpCloneProjectAs, errors.New("network down"))
	awaitProjectState(t, fixture, identity.ProjectProvisioningFailed, func() error {
		return fixture.lifecycle.Created(fixture.ctx, fixture.workspace)
	})
	if err := os.WriteFile(filepath.Join(fixture.workspace.Path, "README.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	awaitProjectState(t, fixture, identity.ProjectProvisioningReady, func() error {
		return fixture.lifecycle.Retry(fixture.ctx, fixture.workspace)
	})
	if clones := cloneCalls(t, fixture); len(clones) != 1 {
		t.Fatalf("clone calls = %d, want only the first", len(clones))
	}
	if settings, _ := fixture.identities.ProjectSettings(fixture.workspace.ID); settings.PendingClone != (identity.ProjectClone{}) {
		t.Fatalf("pending clone survived skip: %+v", settings.PendingClone)
	}
}

func TestProjectClone_startupResumesPendingClone(t *testing.T) {
	fixture := newCloneFixture(t)
	awaitProjectState(t, fixture, identity.ProjectProvisioningReady, func() error {
		return fixture.lifecycle.Startup(fixture.ctx)
	})
	if clones := cloneCalls(t, fixture); len(clones) != 1 {
		t.Fatalf("startup clone calls = %d, want 1", len(clones))
	}
}

func TestCloneFailureDetail_keepsGitDiagnosisOnOneBoundedLine(t *testing.T) {
	long := errors.New("supervisor failed: file worker: exit status 128: fatal: " + strings.Repeat("x", 500))
	if got := cloneFailureDetail(long); !strings.HasPrefix(got, "fatal: ") || len([]rune(got)) != maxCloneFailureRunes+3 {
		t.Fatalf("detail = %q", got)
	}
	plain := errors.New("supervisor rejected: project folder \"app\"\nis not empty")
	if got := cloneFailureDetail(plain); got != "supervisor rejected: project folder \"app\" is not empty" {
		t.Fatalf("detail = %q", got)
	}
}
