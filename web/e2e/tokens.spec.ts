import { adminUser, baseURL } from "./support/env";
import { expect, test } from "./support/fixtures";

test("creates a token whose secret is shown once and works against the API", async ({ page, playwright }) => {
  const name = `portal-token-${Date.now().toString(36)}`;

  await page.goto("/tokens");
  await expect(page.getByRole("heading", { name: "Access tokens", level: 1 })).toBeVisible();
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByRole("group", { name: "Scopes" }).getByRole("checkbox", { name: "Write" }).check();
  await page.getByRole("button", { name: "Create token" }).click();

  const created = page.getByRole("alert").filter({ hasText: `Token ${name} created` });
  await expect(created).toBeVisible();
  const secret = (await created.locator("pre").innerText()).trim();
  expect(secret.length).toBeGreaterThan(20);
  await expect(page.getByRole("row").filter({ hasText: name })).toBeVisible();

  const api = await playwright.request.newContext({ baseURL, storageState: { cookies: [], origins: [] } });
  const anonymous = await api.get("/api/v1/session");
  expect(anonymous.status()).toBe(401);
  const withToken = await api.get("/api/v1/session", { headers: { Authorization: `Bearer ${secret}` } });
  expect(withToken.status(), await withToken.text()).toBe(200);
  expect(((await withToken.json()) as { username: string }).username).toBe(adminUser);
  const wrong = await api.get("/api/v1/session", { headers: { Authorization: `Bearer ${secret}x` } });
  expect(wrong.status()).toBe(401);
  await api.dispose();

  await page.reload();
  await expect(page.getByRole("heading", { name: "Access tokens", level: 1 })).toBeVisible();
  await expect(page.getByRole("row").filter({ hasText: name })).toBeVisible();
  await expect(page.getByText(secret)).toHaveCount(0);
});
