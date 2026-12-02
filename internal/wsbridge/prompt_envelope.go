package wsbridge

import (
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func promptEnvelope(text string, user identity.User, memberCount int) string {
	if memberCount <= 1 {
		return text
	}
	name := strings.NewReplacer("|", "¦", "⟦", "[", "⟧", "]", "\r", " ", "\n", " ").Replace(user.DisplayName)
	return "⟦from:" + name + "|" + user.ID + "⟧\n" + text
}
