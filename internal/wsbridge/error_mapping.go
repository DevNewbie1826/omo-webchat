package wsbridge

import (
	"errors"
	"strings"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/omorpc"
	"github.com/DevNewbie1826/omo-webchat/internal/session"
)

func chatPreparationError(err error) (string, string) {
	switch {
	case errors.Is(err, ErrChatDeleted):
		return "no_chat", "chat not found"
	case errors.Is(err, ErrUnsupportedProvider):
		return "unsupported_provider", ErrUnsupportedProvider.Error()
	case errors.Is(err, ErrEngineRestartRequired):
		return "engine_restart_required", ErrEngineRestartRequired.Error()
	case errors.Is(err, ErrProjectProvisioning):
		return "start_failed", ErrProjectProvisioning.Error()
	case errors.Is(err, cursorstore.ErrAdoptionRequired):
		return "adoption_required", "session must be adopted before opening"
	default:
		return "no_chat", prepareFailedMessage
	}
}

func chatOpenError(err error) (string, string) {
	switch {
	case errors.Is(err, session.ErrSubscriberOverflow):
		return "subscriber_overflow", "could not recover the session stream; please reconnect"
	case errors.Is(err, ErrChatDeleted):
		return "no_chat", "could not open the session; please retry"
	case errors.Is(err, ErrEngineRestartRequired):
		return "engine_restart_required", ErrEngineRestartRequired.Error()
	case errors.Is(err, ErrProjectProvisioning):
		return "start_failed", ErrProjectProvisioning.Error()
	case errors.Is(err, errAttachOnly):
		return "forbidden", errAttachOnly.Error()
	case errors.Is(err, cursorstore.ErrAdoptionRequired):
		return "adoption_required", "session must be adopted before opening"
	case isSessionActiveError(err):
		return "session-active", "session is active in another process"
	case errors.Is(err, engines.ErrCapacity):
		return "engine_capacity", "every engine is busy; please retry shortly"
	case errors.Is(err, engines.ErrOwnerRequired):
		return "engine_owner_required", "this chat must be taken over before it can run"
	case errors.Is(err, engines.ErrOwnerDisabled):
		return "engine_owner_disabled", "the chat owner is disabled"
	case errors.Is(err, engines.ErrProvisioning):
		return "provisioning_failed", "could not prepare the chat owner's account"
	default:
		var stable *omorpc.StableError
		if errors.As(err, &stable) && stable.Code == omorpc.ErrCodeOpenFailed && strings.TrimSpace(stable.Detail) != "" {
			return "start_failed", stable.Error()
		}
		return "start_failed", "could not open the session; please retry"
	}
}
