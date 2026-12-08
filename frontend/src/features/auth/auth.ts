import { ApiError, apiJson, apiVoid } from "../../lib/api";

const authModes = ["password", "sso-dev", "multi-user"] as const;

export type AuthMode = typeof authModes[number];

export interface AuthUser {
  readonly userId: string;
  readonly displayName: string;
  readonly admin: boolean;
  readonly mode: AuthMode;
}

export interface AuthMethods {
  readonly oidc: boolean;
  readonly password: boolean;
}

let authAdmin: boolean | undefined;

function isAuthMode(value: string): value is AuthMode {
  return authModes.some((mode) => mode === value);
}

function parseAuthUser(value: unknown): AuthUser | null {
  if (typeof value !== "object" || value === null
    || !("status" in value) || value.status !== "ok"
    || !("userId" in value) || typeof value.userId !== "string"
    || !("displayName" in value) || typeof value.displayName !== "string"
    || !("admin" in value) || typeof value.admin !== "boolean"
    || !("mode" in value) || typeof value.mode !== "string"
    || !isAuthMode(value.mode)) {
    return null;
  }
  return {
    userId: value.userId,
    displayName: value.displayName,
    admin: value.admin,
    mode: value.mode,
  };
}

export async function getAuthMethods(): Promise<AuthMethods> {
  const value = await apiJson<unknown>("/api/auth/methods");
  if (typeof value !== "object" || value === null
    || !("oidc" in value) || typeof value.oidc !== "boolean"
    || !("password" in value) || typeof value.password !== "boolean") {
    throw new TypeError("Invalid authentication methods response");
  }
  return { oidc: value.oidc, password: value.password };
}

export async function login(password: string): Promise<AuthUser | null> {
  await apiVoid("/api/login", { method: "POST", body: { password } });
  return checkAuth();
}

export async function logout(): Promise<string | undefined> {
  try {
    const value = await apiJson<unknown>("/api/logout", { method: "POST" });
    if (typeof value !== "object" || value === null
      || !("redirect" in value) || typeof value.redirect !== "string") {
      return undefined;
    }
    return value.redirect;
  } finally {
    authAdmin = undefined;
  }
}

export async function checkAuth(): Promise<AuthUser | null> {
  try {
    const user = parseAuthUser(await apiJson<unknown>("/api/auth/check"));
    if (user === null) {
      authAdmin = undefined;
      return null;
    }
    authAdmin = user.admin;
    return user;
  } catch {
    authAdmin = undefined;
    return null;
  }
}

export async function isAdmin(): Promise<boolean> {
  if (authAdmin !== undefined) return authAdmin;
  await checkAuth();
  return authAdmin === true;
}

export function currentUserIsAdmin(): boolean {
  return authAdmin === true;
}

/**
 * Definitive verdict for the websocket upgrade-failure probe: true only when
 * the server answers the auth check with 401. Network errors and other
 * statuses resolve false so a network drop never reads as an expired session.
 */
export async function sessionExpired(): Promise<boolean> {
  try {
    const user = parseAuthUser(await apiJson<unknown>("/api/auth/check"));
    authAdmin = user?.admin;
    return false;
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) authAdmin = undefined;
    return error instanceof ApiError && error.status === 401;
  }
}
