package wsbridge

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/auth"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/wsbridge/testsupport"
)

func AllowAllForTests(userID, wsID string) identity.Role {
	return testsupport.AllowAllForTests(userID, wsID)
}

func LocalAdminForTests(r *http.Request) (auth.Principal, bool) {
	return testsupport.LocalAdminForTests(r)
}
