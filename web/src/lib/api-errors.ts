import type { TFunction } from "i18next";

import { ApiError } from "@/api/client";

export type ErrorOperation =
  | "login"
  | "password"
  | "upload"
  | "delete"
  | "restore"
  | "deprecate"
  | "purge"
  | "token"
  | "namespace";

export type ErrorContext = { operation?: ErrorOperation; format?: string };

export type ExplainedError = {
  message: string;
  serverMessage?: string;
  requestId?: string;
  expandDetails: boolean;
};

const VAGUE_CODES = new Set(["invalid_argument", "conflict"]);

function detailValues(details: Record<string, unknown>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [key, value] of Object.entries(details)) {
    if (typeof value === "string" && value) out[key] = value;
    else if (typeof value === "number" && Number.isFinite(value)) out[key] = String(value);
  }
  return out;
}

function lookup(t: TFunction, key: string, values: Record<string, string>, format?: string): string {
  return t(key, { ...values, context: format, defaultValue: "" });
}

function reasonMessage(
  t: TFunction,
  error: ApiError,
  values: Record<string, string>,
  format?: string,
): string {
  if (!error.reason) return "";
  const key = `apiErrors.reasons.${error.reason}`;
  const unnamed = values.version ? "" : lookup(t, `${key}_unnamed`, values, format);
  return unnamed || lookup(t, key, values, format);
}

export function explainError(t: TFunction, error: unknown, context: ErrorContext = {}): ExplainedError {
  if (!(error instanceof ApiError)) {
    const message = error instanceof Error ? error.message : String(error);
    if (message === "network error" || error instanceof TypeError) {
      return { message: t("apiErrors.network"), serverMessage: message, expandDetails: false };
    }
    return { message, expandDetails: false };
  }
  const values = { ...detailValues(error.details), code: error.code, status: String(error.status) };
  const base = { serverMessage: error.message || undefined, requestId: error.requestId || undefined };
  const byReason = reasonMessage(t, error, values, context.format);
  if (byReason) return { ...base, message: byReason, expandDetails: false };
  if (context.operation) {
    const byOperation = lookup(t, `apiErrors.${context.operation}.${error.code}`, values, context.format);
    if (byOperation) return { ...base, message: byOperation, expandDetails: VAGUE_CODES.has(error.code) };
  }
  const byCode = lookup(t, `apiErrors.codes.${error.code}`, values, context.format);
  if (byCode) return { ...base, message: byCode, expandDetails: VAGUE_CODES.has(error.code) };
  return { ...base, message: t("apiErrors.unknown", values), expandDetails: true };
}
