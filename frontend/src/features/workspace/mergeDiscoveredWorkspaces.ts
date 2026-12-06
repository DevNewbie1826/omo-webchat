import type { Terminal, Workspace, WorkspaceParticipant } from "./workspace";

export interface WorkspaceDiscoveryMerge {
  readonly workspaces: readonly Workspace[];
  readonly newlyExpanded: readonly string[];
  readonly chatGrew: readonly string[];
  readonly metadataChanged: readonly string[];
}

function sameParticipants(
  current: readonly WorkspaceParticipant[] | undefined,
  incoming: readonly WorkspaceParticipant[],
): boolean {
  if (current === undefined || current.length !== incoming.length) return false;
  return incoming.every((participant, index) => {
    const existing = current[index];
    return existing !== undefined && existing.id === participant.id && existing.name === participant.name;
  });
}

function withoutEngineOwnerName(chat: Terminal): Terminal {
  const updated = { ...chat };
  delete updated.engineOwnerName;
  return updated;
}

function mergeChatOwner(current: Terminal, incoming: Terminal): Terminal {
  const ownerChanged = incoming.engineOwner !== undefined && incoming.engineOwner !== current.engineOwner;
  const ownerNameChanged = incoming.engineOwnerName !== undefined
    && incoming.engineOwnerName !== current.engineOwnerName;
  if (!ownerChanged && !ownerNameChanged) return current;
  return {
    ...(ownerChanged ? withoutEngineOwnerName(current) : current),
    ...(incoming.engineOwner !== undefined ? { engineOwner: incoming.engineOwner } : {}),
    ...(incoming.engineOwnerName !== undefined ? { engineOwnerName: incoming.engineOwnerName } : {}),
  };
}

/** Add new chat rows while refreshing server-owned ownership metadata. */
export function mergeDiscoveredWorkspaces(
  current: readonly Workspace[],
  discovered: readonly Workspace[],
): WorkspaceDiscoveryMerge {
  const currentById = new Map(current.map((workspace) => [workspace.id, workspace]));
  const next = [...current];
  const newlyExpanded: string[] = [];
  const chatGrew: string[] = [];
  const metadataChanged: string[] = [];

  for (const incoming of discovered) {
    const existing = currentById.get(incoming.id);
    if (existing === undefined) {
      next.push(incoming);
      // First sighting expands so enrolled chats are visible; later discovery
      // passes do not fight the user's collapse choice.
      newlyExpanded.push(incoming.id);
      continue;
    }

    const incomingChats = new Map(incoming.chats.map((chat) => [chat.id, chat]));
    let chatMetadataChanged = false;
    const refreshedChats = existing.chats.map((chat) => {
      const latest = incomingChats.get(chat.id);
      if (latest === undefined) return chat;
      const refreshed = mergeChatOwner(chat, latest);
      chatMetadataChanged ||= refreshed !== chat;
      return refreshed;
    });
    const knownChatIds = new Set(existing.chats.map((chat) => chat.id));
    const missingChats = incoming.chats.filter((chat) => !knownChatIds.has(chat.id));
    const participantsChanged = incoming.participants !== undefined
      && !sameParticipants(existing.participants, incoming.participants);
    if (missingChats.length === 0 && !participantsChanged && !chatMetadataChanged) continue;

    const index = next.findIndex((workspace) => workspace.id === existing.id);
    next[index] = {
      ...existing,
      ...(participantsChanged ? { participants: incoming.participants } : {}),
      chats: [...refreshedChats, ...missingChats],
    };
    if (missingChats.length > 0) chatGrew.push(existing.id);
    if (participantsChanged || chatMetadataChanged) metadataChanged.push(existing.id);
  }

  return { workspaces: next, newlyExpanded, chatGrew, metadataChanged };
}
