export type Invite = {
  readonly id: string;
  readonly targetKind: "project" | "team";
  readonly targetId: string;
  readonly role: "owner" | "editor" | "follower" | "member" | "manager";
  readonly email?: string;
  readonly invitedBy: string;
  readonly createdAt: string;
  readonly expiresAt: string;
};

export type InviteClaimResult = {
  readonly projectId?: string;
  readonly teamId?: string;
  readonly role: string;
};
