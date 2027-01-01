import { uniqueName } from "./support/env";
import { expect, test } from "./support/fixtures";

test("finds a published package in search and opens its page", async ({ page, registry }) => {
  const name = uniqueName("browse");
  const description = "Package for the browse scenario";
  await registry.publishNpm({ name, version: "1.0.0", description });
  const term = name.slice(name.indexOf("/") + 1);

  await page.goto("/search");
  await expect(page.getByRole("heading", { name: "Search", level: 1 })).toBeVisible();
  await page.getByLabel("Search term", { exact: true }).fill(term);
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page).toHaveURL((url) => url.searchParams.get("q") === term);

  const row = page.getByRole("row").filter({ has: page.getByRole("link", { name, exact: true }) });
  await expect(row).toHaveCount(1);
  await expect(row).toContainText(description);
  await expect(row).toContainText("1.0.0");
  await expect(row).toContainText("npm-hosted");

  await row.getByRole("link", { name, exact: true }).click();
  await expect(page).toHaveURL((url) => url.pathname.startsWith("/components/"));
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  await expect(page.getByRole("heading", { name: "1 version" })).toBeVisible();
  await expect(page.getByRole("link", { name: "npm-hosted", exact: true }).first()).toBeVisible();
  await expect(page.getByText(`npm install ${name}@1.0.0`)).toBeVisible();
});
