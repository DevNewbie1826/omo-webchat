package api

import (
	"net/http"

	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func (s *Server) chatRoutes() []route {
	const chat = "/api/workspaces/{wsId}/chats/{chatId}"
	return []route{
		{method: http.MethodPost, pattern: "/api/workspaces/{wsId}/chats", policy: projectPolicy(identity.RoleEditor), handler: s.handleCreateChat},
		{method: http.MethodPost, pattern: chat + "/takeover", policy: chatPolicy(identity.RoleOwner), handler: s.handleTakeoverChat},
		{method: http.MethodDelete, pattern: chat, policy: editorOwnChatOrOwnerPolicy, handler: s.handleDeleteChat},
		{method: http.MethodPatch, pattern: chat, policy: chatPolicy(identity.RoleEditor), handler: s.handleRenameChat},
		{method: http.MethodPost, pattern: chat + "/touch", policy: followerTouchNoopPolicy, handler: s.handleTouchChat},
		{method: http.MethodGet, pattern: chat + "/activity", policy: chatPolicy(identity.RoleFollower), handler: s.handleGetChatActivity},
		{method: http.MethodGet, pattern: chat + "/history", policy: chatPolicy(identity.RoleFollower), handler: s.handleGetChatHistory},
		{method: http.MethodGet, pattern: chat + "/tasks", policy: chatPolicy(identity.RoleFollower), handler: s.handleGetChatTasks},
		{method: http.MethodGet, pattern: chat + "/dag-runs", policy: chatPolicy(identity.RoleFollower), handler: s.handleListChatDagRuns},
		{method: http.MethodGet, pattern: chat + "/dag-runs/{runId}", policy: chatPolicy(identity.RoleFollower), handler: s.handleGetChatDagRun},
		{method: http.MethodGet, pattern: chat + "/goal", policy: chatPolicy(identity.RoleFollower), handler: s.handleGetChatGoal},
		{method: http.MethodGet, pattern: chat + "/media", policy: chatPolicy(identity.RoleFollower), handler: s.handleGetChatMedia},
		{method: http.MethodPost, pattern: chat + "/upload", policy: chatPolicy(identity.RoleEditor), handler: s.handleUpload},
	}
}
