export type TeamRole = "member" | "manager";

export type Team = {
  readonly id: string;
  readonly name: string;
  readonly ownerId: string;
  readonly members: Readonly<Record<string, TeamRole>>;
};

export type TeamMember = {
  readonly id: string;
  readonly displayName: string;
  readonly email?: string;
  readonly role: TeamRole;
};
