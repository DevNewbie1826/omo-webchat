package main

import "testing"

func TestParseUsers_configures_unverified_email_claim(t *testing.T) {
	users, err := parseUsers("unverified/mallory:root@example.com:Mallory,bob:bob@example.com:Bob")
	if err != nil {
		t.Fatal(err)
	}
	if users[0].EmailVerified {
		t.Fatal("explicitly unverified email was marked verified")
	}
	if !users[1].EmailVerified {
		t.Fatal("legacy user entry no longer defaults to verified")
	}
}
