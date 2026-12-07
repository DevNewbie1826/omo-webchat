import { expect } from "bun:test";
import {
  ChatSocket,
  assertChatToolResult,
  createChat,
  putSharedCredential,
} from "../client.mjs";
import { person } from "../fixture.mjs";
import { queueModelScript } from "../runtime.mjs";

const sharedKey = "row37-shared-provider-key";

export async function sharedCredentialStaysBehindProxy(fixture) {
  const admin = fixture.admin;
  const user = person(fixture, "B");
  await putSharedCredential(admin.client, sharedKey);

  const listed = await user.client.json("/api/me/providers");
  expect(listed.response.status).toBe(200);
  expect(Array.isArray(listed.payload.providers)).toBe(true);
  const openai = listed.payload.providers.find((provider) => provider.id === "openai");
  expect(openai).toBeDefined();

  const login = await user.client.request("/api/me/providers/openai/api-key", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ key: "row37-user-provider-api-key" }),
  });
  expect(login.status).toBe(204);

  const configured = await user.client.json("/api/me/providers");
  expect(configured.response.status).toBe(200);
  expect(Array.isArray(configured.payload.providers)).toBe(true);
  expect(configured.payload.providers.find((provider) => provider.id === "openai")?.status?.configured).toBe(true);

  const logout = await user.client.request("/api/me/providers/openai", { method: "DELETE" });
  expect(logout.status).toBe(204);

  const credential = await admin.client.json("/api/admin/shared-credentials/openai");
  expect(credential.response.status).toBe(200);
  expect(credential.payload.baseUrl).toBe("http://127.0.0.1:18799");
  expect(JSON.stringify(credential.payload).includes(sharedKey)).toBe(false);

  const config = await fixture.suite.compose([
    "exec", "-T", "--user", "root", "webchat", "node", "-e",
    "const fs=require('node:fs');const p='/home/omo/'+process.argv[1]+'/.omo/agent/models.json';const m=JSON.parse(fs.readFileSync(p,'utf8'));const o=m.providers.openai;process.stdout.write(JSON.stringify({hasApiKey:Object.hasOwn(o,'apiKey'),baseUrl:o.baseUrl}));",
    user.account,
  ]);
  expect(config.exitCode).toBe(0);
  expect(JSON.parse(config.stdout)).toMatchObject({ hasApiKey: false });

  const chat = await createChat(user.client, fixture.pb.id, "shared credential proxy");
  await resetModel(fixture);
  const script = {
    id: "scenario-6-proxy",
    authorization: `Bearer ${sharedKey}`,
    command: "id -un && node -e 'const e=process.env;process.stdout.write(JSON.stringify({shell:e.SHELL===\"/bin/bash\",placeholder:e.OPENAI_API_KEY?.startsWith(\"omo-webchat-placeholder-\"),hasPassword:Object.hasOwn(e,\"TH_PASSWORD\"),hasOIDCSecret:Object.hasOwn(e,\"TH_OIDC_CLIENT_SECRET\"),hasSharedKey:Object.values(e).some((value)=>value.includes(\"row37-shared-provider-key\"))}))' && printf '\\nrow37-proxy-turn'",
    expectedResult: "row37-proxy-turn",
    completion: "row37-proxy-turn-complete",
    failureCompletion: "row37-proxy-turn-failed",
  };
  const socket = new ChatSocket(user.client);
  try {
    await socket.connect();
    expect(await socket.bind(fixture.pb.id, chat.id)).toMatchObject({ type: "ready" });
    await socket.setModel("openai");
    await queueModelScript(fixture.suite, script);
    socket.sendPrompt(chat.id, "Use the shared fake provider credential scenario-6-proxy");
    const { result } = await assertChatToolResult(fixture.suite, socket, script);
    const [account, environmentJSON] = JSON.parse(result).result.text.split("\n");
    expect(account).toBe(user.account);
    expect(JSON.parse(environmentJSON)).toEqual({
      shell: true,
      placeholder: true,
      hasPassword: false,
      hasOIDCSecret: false,
      hasSharedKey: false,
    });
  } finally {
    socket.close();
  }

  const requests = await (await fetch(`${fixture.suite.modelOrigin}/__requests`)).json();
  expect(requests.every((request) =>
    request.authorization === `Bearer ${sharedKey}`)).toBe(true);
}

async function resetModel(fixture) {
  const response = await fetch(`${fixture.suite.modelOrigin}/__reset`, { method: "POST" });
  expect(response.status).toBe(204);
}
