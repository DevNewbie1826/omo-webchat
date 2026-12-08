import { configureEngine, createProject } from "./client.mjs";
import { ContainerSuite, waitForContainerState } from "./runtime.mjs";
import { signIn } from "./oidc-client.mjs";

const identities = [
  { key: "A", subject: "row37-a", email: "row37-a@example.test", displayName: "Row37A", hasAccount: true },
  { key: "B", subject: "row37-b", email: "row37-b@example.test", displayName: "Row37B", hasAccount: true },
  { key: "C", subject: "row37-c", email: "row37-c@example.test", displayName: "Row37C", hasAccount: true },
  { key: "D", subject: "row37-admin", email: "row37-admin@example.test", displayName: "Row37Admin", hasAccount: false },
];

export async function startFixture() {
  const suite = new ContainerSuite();
  try {
    await suite.start();
    const signedIn = await Promise.all(identities.map((identity) =>
      signIn(suite, identity.subject, identity.displayName)));
    const people = Object.fromEntries(identities.map((identity) => {
      const login = signedIn.find((candidate) =>
        candidate.displayName === identity.displayName);
      if (login === undefined) throw new Error("Synthetic OIDC user sign-in was not retained");
      return [identity.key, {
        ...login,
        email: identity.email,
        account: "",
      }];
    }));

    const pa = await createProject(suite, people.A.client, "Row37 Project A", projectPath("row37-pa"));
    const pb = await createProject(suite, people.B.client, "Row37 Project B", projectPath("row37-pb"));
    const pc = await createProject(suite, people.C.client, "Row37 Project C", projectPath("row37-pc"));
    const accountIdentities = identities.filter((identity) => identity.hasAccount);
    const accountUsers = accountIdentities.map((identity) => ({
      ...identity,
      userId: people[identity.key].userId,
    }));
    const accountRecords = await waitForAccounts(suite, people.D.client, accountUsers);
    for (const identity of accountIdentities) {
      const account = accountRecords.find((record) => record.email === identity.email);
      if (account === undefined || account.osAccount === "") {
        throw new Error(`No provisioned OS account for ${identity.email}`);
      }
      people[identity.key].account = account.osAccount;
    }
    for (const identity of accountIdentities) {
      await configureEngine(suite, people[identity.key].account);
    }
    return { suite, people, identities, pa, pb, pc, admin: people.D };
  } catch (error) {
    await suite.stop();
    throw error;
  }
}

export async function refreshSessions(fixture) {
  const signedIn = await Promise.all(identities.map((identity) =>
    signIn(fixture.suite, identity.subject, identity.displayName)));
  for (const identity of identities) {
    const login = signedIn.find((candidate) => candidate.displayName === identity.displayName);
    if (login === undefined) throw new Error(`No refreshed OIDC session for ${identity.displayName}`);
    Object.assign(fixture.people[identity.key], login);
  }
}

async function waitForAccounts(suite, adminClient, accountUsers) {
  const userIds = accountUsers.map((user) => user.userId);
  await waitForContainerState(suite, "accounts", JSON.stringify(userIds));
  const response = await adminClient.json("/api/admin/users");
  if (!response.response.ok || !Array.isArray(response.payload)) {
    throw new Error(`Admin user list returned ${response.response.status}`);
  }
  return accountUsers.map((identity) => {
    const account = response.payload.find((user) => user.email === identity.email);
    if (account === undefined || account.id !== identity.userId || account.osAccount === "") {
      throw new Error(`Admin user list did not match the provisioned identity for ${identity.email}`);
    }
    return account;
  });
}

export function person(fixture, key) {
  const value = fixture.people[key];
  if (value === undefined) throw new Error(`Missing synthetic user ${key}`);
  return value;
}

export function projectPath(folder) {
  return `/projects/${folder}`;
}

export async function rootExec(suite, command) {
  const result = await suite.compose([
    "exec", "-T", "--user", "root", "webchat", "bash", "-lc", command,
  ]);
  return result;
}
