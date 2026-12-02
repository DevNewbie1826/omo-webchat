package identity

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/DevNewbie1826/omo-webchat/internal/atomicfile"
)

func writeState(path string, state diskState) error {
	type field struct {
		name  string
		value any
	}
	fields := []field{
		{name: "accounts", value: state.Accounts},
		{name: "grants", value: state.Grants},
		{name: "identities", value: state.Identities},
		{name: "invites", value: state.Invites},
		{name: "projects", value: state.Projects},
		{name: "teams", value: state.Teams},
		{name: "users", value: state.Users},
		{name: "version", value: state.Version},
	}
	if len(state.Groups) > 0 {
		fields = append(fields, field{name: "accountGroups", value: state.Groups})
	}
	if state.NextID > 0 {
		fields = append(fields, field{name: "nextAccountID", value: state.NextID})
	}
	raw := []byte{'{'}
	for index, field := range fields {
		if index > 0 {
			raw = append(raw, ',')
		}
		key, err := json.Marshal(field.name)
		if err != nil {
			return err
		}
		value, err := json.Marshal(field.value)
		if err != nil {
			return err
		}
		raw = append(raw, key...)
		raw = append(raw, ':')
		raw = append(raw, value...)
	}
	raw = append(raw, ',', '"', 'l', 'a', 'y', 'o', 'u', 't', 's', '"', ':')
	layoutIDs := make([]string, 0, len(state.Layouts))
	for userID := range state.Layouts {
		layoutIDs = append(layoutIDs, userID)
	}
	sort.Strings(layoutIDs)
	raw = append(raw, '{')
	for index, userID := range layoutIDs {
		if index > 0 {
			raw = append(raw, ',')
		}
		key, err := json.Marshal(userID)
		if err != nil {
			return err
		}
		layout := state.Layouts[userID]
		if !json.Valid(layout) {
			return fmt.Errorf("invalid layout JSON for user %q", userID)
		}
		raw = append(raw, key...)
		raw = append(raw, ':')
		raw = append(raw, layout...)
	}
	raw = append(raw, '}', '}')
	return atomicfile.WriteBytes(path, raw, 0o600)
}
