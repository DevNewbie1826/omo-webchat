package identity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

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
			"layouts": "layouts", "accounts": "accounts", "accountGroups": "accountGroups",
			"nextAccountID": "",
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
		return map[string]string{
			"projectId": "", "followersCanReadFiles": "", "provisioning": "", "provisioningError": "",
			"pendingClone": "projectClone",
		}
	case "projectClone":
		return map[string]string{"url": "", "userId": ""}
	case "invite":
		return inviteJSONFields()
	case "account":
		return map[string]string{
			"userId": "", "username": "", "uid": "", "gid": "", "home": "",
			"locked": "", "provisioned": "", "deleted": "",
		}
	case "accountGroup":
		return map[string]string{"kind": "", "resourceId": "", "name": "", "gid": "", "deleted": ""}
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
	case "accounts":
		return "account"
	case "accountGroups":
		return "accountGroup"
	case "projects":
		return "project"
	case "layouts":
		return "opaque"
	default:
		return ""
	}
}
