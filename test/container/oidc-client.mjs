import { HttpClient } from "./runtime.mjs";

export async function signIn(suite, subject, expectedDisplayName) {
  const client = new HttpClient(suite.webchat.origin);
  const login = await client.request("/api/auth/oidc/login");
  if (login.status !== 302) throw new Error(`OIDC login returned ${login.status}`);
  const authorizeLocation = login.headers.get("location");
  if (authorizeLocation === null) throw new Error("OIDC login omitted authorize location");
  const authorize = new URL(authorizeLocation);
  if (authorize.origin !== "http://fakeidp:9999") {
    throw new Error("OIDC login did not target the configured fake IdP issuer");
  }

  const selection = await fetch(
    `${suite.idpOrigin}/select?user=${encodeURIComponent(subject)}`,
    { redirect: "manual" },
  );
  if (selection.status !== 200) throw new Error(`Fake IdP user selection returned ${selection.status}`);
  const selectedCookie = selection.headers.getSetCookie()
    .map((value) => value.split(";", 1)[0])
    .join("; ");

  authorize.host = new URL(suite.idpOrigin).host;
  const authorization = await fetch(authorize, {
    headers: { cookie: selectedCookie },
    redirect: "manual",
  });
  if (authorization.status !== 302) {
    throw new Error(`Fake IdP authorization returned ${authorization.status}`);
  }
  const callbackLocation = authorization.headers.get("location");
  if (callbackLocation === null) throw new Error("Fake IdP omitted callback location");
  const callback = new URL(callbackLocation);
  if (callback.origin !== suite.webchat.origin) {
    throw new Error("Fake IdP callback did not preserve the published webchat redirect URI");
  }
  const callbackResponse = await client.request(`${callback.pathname}${callback.search}`, {
    headers: { cookie: client.cookieHeader() },
  });
  if (callbackResponse.status !== 200 && callbackResponse.status !== 303) {
    throw new Error(`OIDC callback returned ${callbackResponse.status}`);
  }
  const check = await client.json("/api/auth/check");
  if (check.response.status !== 200 || check.payload.displayName !== expectedDisplayName) {
    throw new Error("OIDC session did not resolve to the selected synthetic identity");
  }
  return { client, userId: check.payload.userId, displayName: check.payload.displayName };
}
