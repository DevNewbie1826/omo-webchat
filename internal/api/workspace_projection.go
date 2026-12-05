package api

import (
	"sort"

	"github.com/DevNewbie1826/omo-webchat/internal/cursorstore"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

type chatResponse struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	NameSource      string `json:"nameSource,omitempty"`
	WsID            string `json:"wsId"`
	CWD             string `json:"cwd"`
	PiSessionID     string `json:"piSessionId,omitempty"`
	Provider        string `json:"provider"`
	EngineOwner     string `json:"engineOwner,omitempty"`
	EngineOwnerName string `json:"engineOwnerName,omitempty"`
	CreatedAt       int64  `json:"createdAt"`
	LastUsedAt      int64  `json:"lastUsedAt,omitempty"`
	CanDelete       bool   `json:"canDelete,omitempty"`
	createdBy       string `json:"-"`
}

type workspaceParticipant struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type workspaceResponse struct {
	ID                    string                 `json:"id"`
	Name                  string                 `json:"name"`
	Path                  string                 `json:"path"`
	Role                  string                 `json:"role,omitempty"`
	Status                string                 `json:"status,omitempty"`
	ProvisioningError     string                 `json:"provisioningError,omitempty"`
	FollowersCanReadFiles bool                   `json:"followersCanReadFiles,omitempty"`
	Participants          []workspaceParticipant `json:"participants,omitempty"`
	Chats                 []chatResponse         `json:"chats"`
}

func projectChat(c cursorstore.Chat) chatResponse {
	sessionIdentity := c.SessionFile
	if sessionIdentity == "" {
		sessionIdentity = c.DurableSessionID
	}
	engineOwner := c.EngineOwner
	if engineOwner == "" {
		engineOwner = c.CreatedBy
	}
	createdAt := cursorstore.RecencyMillis(cursorstore.Chat{CreatedAt: c.CreatedAt})
	lastUsedAt := cursorstore.RecencyMillis(cursorstore.Chat{LastUsedAt: c.LastUsedAt})
	return chatResponse{
		ID: c.ID, Name: c.Name, NameSource: c.NameSource, WsID: c.WorkspaceID, CWD: c.CWD,
		PiSessionID: sessionIdentity, Provider: "omo", EngineOwner: engineOwner,
		CreatedAt: createdAt, LastUsedAt: lastUsedAt, createdBy: c.CreatedBy,
	}
}

func (s *Server) projectWorkspace(ws cursorstore.Workspace) workspaceResponse {
	rows := s.cursors.ListChats(ws.ID)
	sort.SliceStable(rows, func(i, j int) bool {
		ai, aj := cursorstore.RecencyMillis(rows[i]), cursorstore.RecencyMillis(rows[j])
		if ai != aj {
			return ai > aj
		}
		return rows[i].ID < rows[j].ID
	})
	chats := make([]chatResponse, len(rows))
	for i, c := range rows {
		chats[i] = projectChat(c)
	}
	return workspaceResponse{ID: ws.ID, Name: ws.Name, Path: ws.Path, Chats: chats}
}

func (s *Server) projectWorkspaceFor(ws cursorstore.Workspace, userID string, role identity.Role) workspaceResponse {
	response := s.projectWorkspace(ws)
	response.Role = role.String()
	if s.identities != nil {
		if settings, ok := s.identities.ProjectSettings(ws.ID); ok {
			response.FollowersCanReadFiles = settings.FollowersCanReadFiles
			response.Status = string(settings.Provisioning)
			response.ProvisioningError = settings.ProvisioningError
		}
	}
	if s.authorizer != nil {
		users := s.authorizer.ProjectParticipants(ws.ID)
		response.Participants = make([]workspaceParticipant, 0, len(users))
		for _, user := range users {
			response.Participants = append(response.Participants, workspaceParticipant{ID: user.ID, Name: user.DisplayName})
		}
	}
	names := make(map[string]string, len(response.Participants))
	for _, participant := range response.Participants {
		names[participant.ID] = participant.Name
	}
	for i := range response.Chats {
		chat := &response.Chats[i]
		chat.CanDelete = role == identity.RoleOwner || role == identity.RoleEditor && chat.createdBy == userID
		chat.EngineOwnerName = names[chat.EngineOwner]
	}
	return response
}
