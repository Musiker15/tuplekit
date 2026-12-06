// SPDX-License-Identifier: AGPL-3.0-only
import createClient from "openapi-fetch";
import type { components, paths } from "./schema";

export type Schemas = components["schemas"];
export type Session = Schemas["Session"];
export type User = Schemas["User"];
export type Connection = Schemas["Connection"];
export type Assignment = Schemas["Assignment"];
export type RoleInput = Schemas["RoleInput"];
export type Role = Schemas["Role"];
export type AuditEntry = Schemas["AuditEntry"];

/** Base URL of the API, relative to the <base href> the server sets. */
export const apiBase = new URL("api/v1", document.baseURI).href;

let csrfToken = "";

/** Remembers the CSRF token from GET /session for changing requests. */
export function setCsrfToken(token: string | undefined) {
  csrfToken = token ?? "";
}

/** The CSRF token for requests that do not go through the API client (uploads). */
export function getCsrfToken(): string {
  return csrfToken;
}

export const api = createClient<paths>({ baseUrl: apiBase, credentials: "same-origin" });

api.use({
  onRequest({ request }) {
    if (request.method !== "GET" && csrfToken) {
      request.headers.set("X-CSRF-Token", csrfToken);
    }
    return request;
  },
});

/** An error answer of the API. The code is translated by the interface. */
export class ApiError extends Error {
  constructor(
    public readonly status: number,
    public readonly code: string,
    message: string,
    public readonly field?: string,
  ) {
    super(message);
  }
}

type Result<T> = { data?: T; error?: unknown; response: Response };

/** Unwraps an openapi-fetch result and throws ApiError on failure. */
export async function call<T>(promise: Promise<Result<T>>): Promise<T> {
  let res: Result<T>;
  try {
    res = await promise;
  } catch {
    throw new ApiError(0, "network", "network error");
  }
  if (res.response.ok) {
    return res.data as T;
  }
  const body = res.error as
    { error?: { code?: string; message?: string; field?: string } } | undefined;
  throw new ApiError(
    res.response.status,
    body?.error?.code ?? "internal",
    body?.error?.message ?? res.response.statusText,
    body?.error?.field,
  );
}
