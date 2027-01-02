import createClient from "openapi-fetch";

import type { components, paths } from "./schema";

export type Schemas = components["schemas"];
export type Repository = Schemas["Repository"];
export type RepositoryInput = Schemas["RepositoryInput"];
export type RepositoryUpdate = Schemas["RepositoryUpdate"];
export type Asset = Schemas["Asset"];
export type TokenScope = Schemas["TokenScope"];
export type User = Schemas["User"];
export type GrantInput = Schemas["GrantInput"];
export type SessionInfo = Schemas["SessionInfo"];
export type ErrorCode = Schemas["ErrorCode"];
export type ErrorReason = Schemas["ErrorReason"];
export type ErrorDetails = Record<string, unknown>;
export type UploadResult = Schemas["UploadResult"];

export const CLIENT_HEADER = "X-Pkg-Client";

export class ApiError extends Error {
  readonly code: ErrorCode;
  readonly status: number;
  readonly requestId?: string;
  readonly reason?: ErrorReason;
  readonly details: ErrorDetails;

  constructor(
    status: number,
    code: ErrorCode,
    message: string,
    requestId?: string,
    reason?: ErrorReason,
    details?: ErrorDetails,
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.requestId = requestId;
    this.reason = reason;
    this.details = details ?? {};
  }
}

export const api = createClient<paths>({
  baseUrl: `${globalThis.location?.origin ?? ""}/api/v1`,
  credentials: "same-origin",
  fetch: (request) => globalThis.fetch(request),
  headers: { [CLIENT_HEADER]: "portal" },
});

type Result<T> = { data?: T; error?: unknown; response: Response };

export function toApiError(status: number, body: unknown): ApiError {
  if (body && typeof body === "object" && "code" in body && "message" in body) {
    const e = body as Schemas["Error"];
    return new ApiError(status, e.code, e.message, e.request_id, e.reason, e.details);
  }
  return new ApiError(status, status >= 500 ? "internal" : "invalid_argument", `HTTP ${status}`);
}

export async function unwrap<T>(promise: Promise<Result<T>>): Promise<T> {
  const { data, error, response } = await promise;
  if (!response.ok) {
    throw toApiError(response.status, error);
  }
  return data as T;
}
