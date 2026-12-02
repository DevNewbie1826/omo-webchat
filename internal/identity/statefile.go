package identity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

func decodeState(raw []byte, state *diskState) error {
	if err := validateJSONKeys(raw); err != nil {
		return fmt.Errorf("invalid identity state keys: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("decode state shape: %w", err)
	}
	if fields == nil {
		return errors.New("identity state must be an object")
	}
	version, ok := fields["version"]
	if !ok || bytes.Equal(bytes.TrimSpace(version), []byte("null")) {
		return errors.New("missing identity state version")
	}
	for _, key := range []string{"users", "identities", "teams", "grants", "invites", "projects", "layouts", "accounts"} {
		section, ok := fields[key]
		if !ok {
			return fmt.Errorf("missing identity state section %q", key)
		}
		var values map[string]json.RawMessage
		if err := json.Unmarshal(section, &values); err != nil || values == nil {
			return fmt.Errorf("identity state section %q must be an object", key)
		}
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(state); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if state.Users == nil || state.Identities == nil || state.Teams == nil || state.Grants == nil ||
		state.Invites == nil || state.Projects == nil || state.Layouts == nil || state.Accounts == nil {
		return errors.New("identity state sections must be objects")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return fmt.Errorf("trailing data: %w", err)
	}
	if state.Version != 1 {
		return fmt.Errorf("unsupported version %d", state.Version)
	}
	for key, user := range state.Users {
		if key == "" || user.ID != key {
			return errors.New("invalid user key")
		}
	}
	for key, identity := range state.Identities {
		if identityKey(identity.Issuer, identity.Subject) != key || identity.Issuer == "" ||
			identity.Subject == "" || identity.UserID == "" {
			return errors.New("invalid identity key")
		}
		if _, ok := state.Users[identity.UserID]; !ok {
			return errors.New("identity references missing user")
		}
	}
	for key, team := range state.Teams {
		if key == "" || team.ID != key {
			return errors.New("invalid team key")
		}
		if _, ok := state.Users[team.OwnerID]; !ok {
			return errors.New("team references missing owner")
		}
		for _, role := range team.Members {
			if role != TeamMember && role != TeamManager {
				return errors.New("invalid team role")
			}
		}
		for userID := range team.Members {
			if _, ok := state.Users[userID]; !ok {
				return errors.New("team references missing member")
			}
		}
	}
	for key, grant := range state.Grants {
		if key != grantKey(grant.ProjectID, grant.Principal) || !validRole(grant.Role) ||
			grant.Role == RoleNone || !validPrincipal(grant.Principal) {
			return errors.New("invalid grant")
		}
		kind, id, _ := strings.Cut(grant.Principal, ":")
		switch kind {
		case "user":
			if _, ok := state.Users[id]; !ok {
				return errors.New("grant references missing user")
			}
		case "team":
			if _, ok := state.Teams[id]; !ok {
				return errors.New("grant references missing team")
			}
		}
	}
	for key, project := range state.Projects {
		if key == "" || project.ProjectID != key {
			return errors.New("invalid project key")
		}
	}
	for _, layout := range state.Layouts {
		if !json.Valid(layout) {
			return errors.New("invalid layout JSON")
		}
	}
	return nil
}

func validateJSONKeys(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	return validateJSONValue(decoder, "root")
}

func validateJSONValue(decoder *json.Decoder, shape string) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		fields := jsonObjectFields(shape)
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := token.(string)
			if !ok {
				return errors.New("object key is not a string")
			}
			if shape != "opaque" {
				if _, duplicate := seen[key]; duplicate {
					return fmt.Errorf("duplicate object key %q", key)
				}
				seen[key] = struct{}{}
			}
			childShape, known := fields[key]
			if fields != nil && !known {
				return fmt.Errorf("unknown or incorrectly cased field %q", key)
			}
			if shape == "opaque" {
				childShape = "opaque"
			} else if fields == nil {
				childShape = jsonMapValueShape(shape)
			}
			if err := validateJSONValue(decoder, childShape); err != nil {
				return err
			}
		}
		_, err := decoder.Token()
		return err
	case '[':
		for decoder.More() {
			childShape := ""
			if shape == "opaque" {
				childShape = "opaque"
			}
			if err := validateJSONValue(decoder, childShape); err != nil {
				return err
			}
		}
		_, err := decoder.Token()
		return err
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
}

func jsonObjectFields(shape string) map[string]string {
	switch shape {
	case "root":
		return map[string]string{
			"version": "", "users": "users", "identities": "identities", "teams": "teams",
			"grants": "grants", "invites": "invites", "projects": "projects",
			"layouts": "layouts", "accounts": "accounts",
		}
	case "user":
		return map[string]string{
			"id": "", "displayName": "", "email": "", "emailVerified": "", "admin": "",
			"disabled": "", "createdAt": "", "lastLoginAt": "",
		}
	case "identity":
		return map[string]string{"issuer": "", "subject": "", "userId": ""}
	case "team":
		return map[string]string{"id": "", "name": "", "ownerId": "", "members": "members"}
	case "grant":
		return map[string]string{"projectId": "", "principal": "", "role": ""}
	case "project":
		return map[string]string{"projectId": "", "followersCanReadFiles": ""}
	case "invite":
		return inviteJSONFields()
	case "empty":
		return map[string]string{}
	default:
		return nil
	}
}

func jsonMapValueShape(shape string) string {
	switch shape {
	case "users":
		return "user"
	case "identities":
		return "identity"
	case "teams":
		return "team"
	case "grants":
		return "grant"
	case "invites":
		return "invite"
	case "accounts":
		return "empty"
	case "projects":
		return "project"
	case "layouts":
		return "opaque"
	default:
		return ""
	}
}

func identityKey(issuer, subject string) string {
	return strconv.Itoa(len(issuer)) + ":" + issuer + subject
}

func grantKey(projectID, principal string) string {
	return strconv.Itoa(len(projectID)) + ":" + projectID + principal
}

func validPrincipal(principal string) bool {
	kind, id, ok := strings.Cut(principal, ":")
	return ok && id != "" && (kind == "user" || kind == "team")
}

func validRole(role Role) bool {
	return role <= RoleOwner
}
