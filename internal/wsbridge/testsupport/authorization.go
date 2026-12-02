package testsupport

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func AllowAllForTests(string, string) identity.Role {
	return identity.RoleOwner
}

func LocalAdminForTests(*http.Request) (auth.Principal, bool) {
	return auth.Principal{UserID: "local", Admin: true}, true
}
