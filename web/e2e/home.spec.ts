import { uniqueName } from "./support/env";
import { expect, test } from "./support/fixtures";

test("the overview searches, recommends groups and lists recent packages", async ({ page, registry }) => {
  const name = uniqueName("home");
  await registry.publishNpm({ name, version: "1.0.0", description: "Shown on the overview" });

  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Find and use internal packages", level: 1 })).toBeVisible();

  const start = page.getByRole("region", { name: "Getting started" });
  await expect(start.getByText("Recommended for installing: npm-group")).toBeVisible();
  await expect(start.getByRole("link", { name: "npm user guide" })).toHaveAttribute("href", "/guide/npm");

  const recent = page.getByRole("region", { name: "Recently published internal packages" });
  await expect(recent.getByRole("link", { name, exact: true })).toBeVisible();

  await page.getByRole("textbox", { name: "Search term" }).fill(name);
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page).toHaveURL((url) => url.pathname === "/search" && url.searchParams.get("q") === name);
  await expect(page.getByRole("link", { name, exact: true })).toBeVisible();
});

test("narrow screens get a menu button for the navigation", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/repositories");
  const nav = page.getByRole("navigation", { name: "Main navigation" });
  await expect(nav).toHaveCount(0);
  await page.getByRole("button", { name: "Menu" }).click();
  await nav.getByRole("link", { name: "Search" }).click();
  await expect(page).toHaveURL(/\/search$/);
});
