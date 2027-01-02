import { mkdir, writeFile } from "node:fs/promises";
import { dirname } from "node:path";

import { expect, test as setup } from "@playwright/test";

import {
  adminPassword,
  adminUser,
  authFile,
  initialPassword,
  portalHeaders,
  scope,
  tokenFile,
} from "./support/env";

setup("log in and change the forced initial password", async ({ page, request }) => {
  const probe = await request.post("/api/v1/session", {
    headers: portalHeaders,
    data: { username: adminUser, password: initialPassword },
  });
  const firstLogin = probe.status() === 200;
  if (!firstLogin) {
    setup.info().annotations.push({ type: "note", description: "the initial password was already changed" });
  }

  await page.goto("/login");
  await expect(page.getByRole("heading", { name: "Log in to Packhouse" })).toBeVisible();
  await page.getByLabel("Username", { exact: true }).fill(adminUser);
  await page.getByLabel("Password", { exact: true }).fill(firstLogin ? initialPassword : adminPassword);
  await page.getByRole("button", { name: "Log in", exact: true }).click();

  if (firstLogin) {
    await expect(page).toHaveURL((url) => url.pathname === "/password");
    await expect(page.getByRole("heading", { name: "Change password" })).toBeVisible();
    await expect(page.getByText("You must change your password before continuing.")).toBeVisible();
    await page.getByLabel("Current password", { exact: true }).fill(initialPassword);
    await page.getByLabel("New password", { exact: true }).fill(adminPassword);
    await page.getByLabel("Confirm new password", { exact: true }).fill(adminPassword);
    await page.getByRole("button", { name: "Change password" }).click();
  }

  await expect(page).toHaveURL((url) => url.pathname === "/");
  await expect(page.getByRole("heading", { name: "Find and use internal packages", level: 1 })).toBeVisible();
  await page.getByRole("link", { name: "Repositories" }).click();
  await expect(page.getByRole("heading", { name: "Repositories", level: 1 })).toBeVisible();
  await expect(page.getByRole("link", { name: "Tokens" })).toBeVisible();
  await expect(page.getByRole("link", { name: "npm-hosted", exact: true })).toBeVisible();

  await mkdir(dirname(authFile), { recursive: true });
  await page.context().storageState({ path: authFile });

  const session = await page.request.get("/api/v1/session", { headers: portalHeaders });
  expect(session.status()).toBe(200);
  const info = (await session.json()) as { groups: string[]; must_change_password: boolean };
  expect(info.must_change_password).toBe(false);

  const token = await page.request.post("/api/v1/tokens", {
    headers: portalHeaders,
    data: { name: `portal-e2e-${Date.now()}`, scopes: ["read", "write", "delete"], expires_in_days: 1 },
  });
  expect(token.status(), await token.text()).toBe(201);
  const { secret } = (await token.json()) as { secret: string };
  await writeFile(tokenFile, JSON.stringify({ token: secret }));

  const namespace = await page.request.post("/api/v1/namespaces", {
    headers: portalHeaders,
    data: { format: "npm", prefix: scope, owner_group: info.groups[0] ?? "pkg-admins" },
  });
  expect([201, 409], await namespace.text()).toContain(namespace.status());
});
