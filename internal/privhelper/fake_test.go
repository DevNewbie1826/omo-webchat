package privhelper

import (
	"context"
	"errors"
	"testing"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

func TestFake_records_calls_and_returns_programmed_failure(t *testing.T) {
	fake := NewFake()
	wantErr := errors.New("account database unavailable")
	fake.Fail(privproto.OpEnsureUser, wantErr)

	err := fake.EnsureUser(context.Background(), privproto.EnsureUserArgs{
		Username: "omo-u-aaaaaaaaaa", UID: 20001, GID: 20001, Home: "/home/omo-u-aaaaaaaaaa",
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("EnsureUser() error = %v, want wrapped failure", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Op != privproto.OpEnsureUser {
		t.Fatalf("Calls() = %#v, want one ensure-user call", calls)
	}
}

func TestFake_Events_emits_supervisor_events(t *testing.T) {
	fake := NewFake()
	want := privproto.Event{Event: privproto.EventEngineExited}
	if err := fake.Emit(want); err != nil {
		t.Fatal(err)
	}
	if got := <-fake.Events(); got.Event != want.Event {
		t.Fatalf("event = %q, want %q", got.Event, want.Event)
	}
	if err := fake.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFake_rejects_invalid_arguments_like_supervisor(t *testing.T) {
	tests := []struct {
		name string
		call func(*Fake) error
	}{
		{
			name: "root username and traversal home",
			call: func(fake *Fake) error {
				return fake.EnsureUser(context.Background(), privproto.EnsureUserArgs{
					Username: "root", UID: 0, GID: 0, Home: "../../etc",
				})
			},
		},
		{
			name: "non-https clone URL",
			call: func(fake *Fake) error {
				return fake.CloneAs(context.Background(), privproto.CloneAsArgs{
					Username: "omo-u-aaaaaaaaaa", URL: "file:///etc",
				})
			},
		},
		{
			name: "non-https project clone URL",
			call: func(fake *Fake) error {
				return fake.CloneProjectAs(context.Background(), privproto.CloneProjectAsArgs{
					Username: "omo-u-aaaaaaaaaa", URL: "file:///etc", Dst: "/projects/app",
				})
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := NewFake()
			if err := test.call(fake); !errors.Is(err, ErrRejected) {
				t.Fatalf("fake call error = %v, want ErrRejected", err)
			}
		})
	}
}
