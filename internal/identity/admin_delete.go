package identity

type adminDeletionPlan struct {
	user      User
	manager   string
	transfers map[string]string
}

// ValidateAdminDeleteUser checks whether a deletion can commit without changing
// identity state. Callers that must perform external work first can fail before
// that work when deletion is already invalid.
func (s *Store) ValidateAdminDeleteUser(deletion AdminUserDeletion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := validateAdminUserDeletion(&s.data, deletion)
	return err
}

func validateAdminUserDeletion(state *diskState, deletion AdminUserDeletion) (adminDeletionPlan, error) {
	if deletion.ActorID == "" || deletion.UserID == "" {
		return adminDeletionPlan{}, ErrInvalid
	}
	if !callerIsAdmin(*state, deletion.ActorID) {
		return adminDeletionPlan{}, ErrForbidden
	}
	user, ok := state.Users[deletion.UserID]
	if !ok {
		return adminDeletionPlan{}, ErrNotFound
	}
	if user.ID == "local" {
		return adminDeletionPlan{}, ErrProtectedUser
	}
	if user.Admin && !user.Disabled && enabledAdminCount(*state) == 1 {
		return adminDeletionPlan{}, ErrLastAdmin
	}
	manager, err := teamOwnerSuccessor(*state, deletion.ActorID, user.ID)
	if err != nil {
		return adminDeletionPlan{}, err
	}
	transfers, err := validatedTransfers(*state, user.ID, deletion.TransferTo)
	if err != nil {
		return adminDeletionPlan{}, err
	}
	if blocked := lastOwnedProjects(*state, user.ID, transfers, deletion.Orphan); len(blocked) > 0 {
		return adminDeletionPlan{}, &LastProjectOwnerError{ProjectIDs: blocked}
	}
	return adminDeletionPlan{user: user, manager: manager, transfers: transfers}, nil
}
