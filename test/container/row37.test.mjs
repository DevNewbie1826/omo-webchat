import { afterAll, beforeAll, expect, test } from "bun:test";
import { accountsAndRestart, authMethods, projectFileIsolation } from "./scenarios/core.mjs";
import {
  followerCanStreamButCannotSend,
  promotedEditorUsesChatOwnerEngine,
  revokedMemberLosesLiveBinding,
  takeoverMovesEngineOwner,
} from "./scenarios/access.mjs";
import { skillsAreLayeredByScope } from "./scenarios/skills.mjs";
import { sharedCredentialStaysBehindProxy } from "./scenarios/credentials.mjs";
import { runtimeHardening } from "./scenarios/hardening.mjs";
import { legacyImportSupportsTakeover } from "./scenarios/legacy.mjs";
import { startFixture } from "./fixture.mjs";

let fixture;

beforeAll(async () => {
  fixture = await startFixture();
}, 900000);

afterAll(async () => {
  await fixture?.suite.stop();
});

test("scenario 0: healthy fake OIDC service enables OIDC login", async () => {
  await authMethods(fixture);
}, 900000);

test("scenario 1: users own isolated projects and retain UIDs after restart", async () => {
  await accountsAndRestart(fixture);
}, 900000);

test("scenario 2: cross-project tool reads are denied while owner reads succeed", async () => {
  await projectFileIsolation(fixture);
}, 900000);

test("scenario 3: project followers stream chat but cannot send", async () => {
  await followerCanStreamButCannotSend(fixture);
}, 900000);

test("scenario 4: editor sends to owner chat using engine owner account", async () => {
  await promotedEditorUsesChatOwnerEngine(fixture);
}, 900000);

test("scenario 5: global team and user skills are isolated and reloadable", async () => {
  await skillsAreLayeredByScope(fixture);
}, 900000);

test("scenario 6: shared credentials proxy without entering engine environment", async () => {
  await sharedCredentialStaysBehindProxy(fixture);
}, 900000);

test("scenario 7: membership revocation detaches the follower socket", async () => {
  await revokedMemberLosesLiveBinding(fixture);
}, 900000);

test("scenario 8: chat takeover changes the engine owner", async () => {
  await takeoverMovesEngineOwner(fixture);
}, 900000);

test("scenario 9: runtime hardening preserves ACLs and cleans up processes", async () => {
  await runtimeHardening(fixture);
}, 900000);

test("scenario 10: legacy import supports takeover and resumed history", async () => {
  await legacyImportSupportsTakeover(fixture);
}, 900000);
