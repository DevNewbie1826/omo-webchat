// Command fakeidp serves the oidctest fake OpenID Connect provider on a fixed
// address for live-server and container QA. Users are given as
// subject:email:name triples; prefix a subject with "unverified/" to issue an
// unverified email claim. GET /select?user=<subject> picks the account the next
// authorization signs in (stored in a cookie for curl cookie jars).
package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/oidc/oidctest"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:9999", "listen address")
	issuer := flag.String("issuer", "", "issuer URL (default http://<addr>)")
	clientID := flag.String("client-id", "webchat", "accepted client id")
	clientSecret := flag.String("client-secret", "", "accepted client secret (or FAKEIDP_CLIENT_SECRET)")
	users := flag.String("users", "alice:alice@example.com:Alice,bob:bob@example.com:Bob", "users as subject:email:name; prefix subject with unverified/ for an unverified email")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(*addr, *issuer, *clientID, *clientSecret, *users); err != nil {
		logger.Error("fakeidp", "err", err)
		os.Exit(1)
	}
}

func run(addr, issuer, clientID, clientSecret, rawUsers string) error {
	if issuer == "" {
		issuer = "http://" + addr
	}
	if clientSecret == "" {
		clientSecret = os.Getenv("FAKEIDP_CLIENT_SECRET")
	}
	if clientSecret == "" {
		return errors.New("a client secret is required (-client-secret or FAKEIDP_CLIENT_SECRET)")
	}
	users, err := parseUsers(rawUsers)
	if err != nil {
		return err
	}
	idp, err := oidctest.New(oidctest.Config{Issuer: issuer, ClientID: clientID, ClientSecret: clientSecret, Users: users})
	if err != nil {
		return err
	}
	server := &http.Server{Addr: addr, Handler: idp, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stderr, "fakeidp issuer %s listening on %s\n", issuer, addr)
	return server.ListenAndServe()
}

func parseUsers(raw string) ([]oidctest.User, error) {
	var users []oidctest.User
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		verified := true
		if strings.HasPrefix(entry, "unverified/") {
			entry = strings.TrimPrefix(entry, "unverified/")
			verified = false
		}
		parts := strings.SplitN(entry, ":", 3)
		if len(parts) != 3 || parts[0] == "" {
			return nil, fmt.Errorf("user %q must be subject:email:name", entry)
		}
		users = append(users, oidctest.User{Subject: parts[0], Email: parts[1], EmailVerified: verified, Name: parts[2]})
	}
	return users, nil
}
