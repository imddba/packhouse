import { getI18n } from "react-i18next";

import { ApiError } from "@/api/client";
import en from "@/locales/en.json";

import { explainError } from "./api-errors";

const t = () => getI18n().getFixedT("en");
const zh = () => getI18n().getFixedT("zh-CN");
const CODES = [
  "not_found",
  "conflict",
  "invalid_argument",
  "unauthenticated",
  "forbidden",
  "payload_too_large",
  "method_not_allowed",
  "unavailable",
  "bad_gateway",
  "account_locked",
  "password_change_required",
  "checksum_mismatch",
  "rate_limited",
  "internal",
];

describe("explainError", () => {
  it("has a localized message for every error code of the API", () => {
    expect(Object.keys(en.apiErrors.codes).sort()).toEqual([...CODES].sort());
  });

  it("explains a reason with the facts the server returned", () => {
    const err = new ApiError(409, "conflict", "file already exists", "req-1", "version_exists", {
      version: "1.0.1",
      repository: "maven-releases",
    });
    expect(explainError(zh(), err, { operation: "upload", format: "maven" })).toEqual({
      message: "版本 1.0.1 已发布过，版本号不能复用，请发布新版本。",
      serverMessage: "file already exists",
      requestId: "req-1",
      expandDetails: false,
    });
  });

  it("uses format variants and wording without a version", () => {
    const npm = new ApiError(409, "conflict", "m", "r", "version_purged", {
      package: "@a/b",
      version: "2.0.0",
    });
    expect(explainError(t(), npm, { format: "npm" }).message).toMatch(
      /^@a\/b@2\.0\.0 was published and later removed/,
    );
    expect(explainError(t(), npm, { format: "maven" }).message).toMatch(/^Version 2\.0\.0 was purged/);
    const unnamed = new ApiError(409, "conflict", "m", "r", "version_exists", { path: "a/b" });
    expect(explainError(t(), unnamed).message).toMatch(/^This file already exists/);
  });

  it("tells a failed login apart from an expired session", () => {
    const err = new ApiError(401, "unauthenticated", "authentication required", "r");
    expect(explainError(t(), err, { operation: "login" }).message).toBe("Wrong username or password.");
    expect(explainError(t(), err).message).toMatch(/session has expired/);
  });

  it("opens the server details for vague codes and unknown codes", () => {
    const vague = explainError(
      t(),
      new ApiError(400, "invalid_argument", "coordinates contain invalid characters", "r"),
    );
    expect(vague.expandDetails).toBe(true);
    expect(vague.serverMessage).toBe("coordinates contain invalid characters");
    const unknown = explainError(t(), new ApiError(418, "teapot", "short and stout", "r", "brewing"));
    expect(unknown.message).toMatch(/teapot, HTTP 418/);
    expect(unknown.expandDetails).toBe(true);
    const known = explainError(t(), new ApiError(403, "forbidden", "permission denied", "r"), {
      operation: "upload",
    });
    expect(known.message).toMatch(/^You may not publish to this repository/);
  });

  it("explains network failures and plain errors", () => {
    expect(explainError(t(), new Error("network error")).message).toMatch(/cannot be reached/);
    expect(explainError(t(), new Error("boom")).message).toBe("boom");
  });
});
