import { fileURLToPath } from "node:url";

export const baseURL = process.env.PKG_E2E_URL ?? "http://localhost:8080";
export const initialPassword = process.env.PKG_E2E_ADMIN_PASSWORD ?? "e2e-initial-password";
export const adminPassword = `${initialPassword}-portal`;
export const adminUser = "admin";
export const scope = "@portal-e2e";
export const authFile = fileURLToPath(new URL("../../playwright/.auth/admin.json", import.meta.url));
export const tokenFile = fileURLToPath(new URL("../../playwright/.auth/token.json", import.meta.url));
export const portalHeaders = { "X-Pkg-Client": "portal" };

export function uniqueName(prefix: string): string {
  const suffix = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`;
  return `${scope}/${prefix}-${suffix}`;
}
