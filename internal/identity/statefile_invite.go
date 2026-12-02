package identity

func inviteJSONFields() map[string]string {
	return map[string]string{
		"id": "", "targetKind": "", "targetId": "", "role": "", "email": "",
		"tokenHash": "", "invitedBy": "", "createdAt": "", "expiresAt": "", "status": "",
	}
}
