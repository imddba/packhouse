import { uniqueName } from "./support/env";
import { expect, test } from "./support/fixtures";

test("deprecates, deletes and restores an npm version from the portal", async ({ page, registry }) => {
  const name = uniqueName("lifecycle");
  await registry.publishNpm({ name, version: "1.0.0", description: "Lifecycle package" });
  await registry.publishNpm({ name, version: "1.1.0", description: "Lifecycle package" });
  const component = await registry.findComponent(name);

  await page.goto(`/components/${component.id}`);
  const older = page.getByRole("row").filter({ has: page.getByRole("link", { name: "1.0.0", exact: true }) });
  await page.getByRole("button", { name: `Deprecate ${name} 1.0.0` }).click();
  const deprecate = page.getByRole("dialog", { name: `Deprecate ${name} 1.0.0` });
  await deprecate.getByLabel("Message").fill("use 1.1.0");
  await deprecate.getByRole("button", { name: "Deprecate" }).click();
  await expect(older.getByText("Deprecated")).toBeVisible();

  await page.getByRole("button", { name: `Remove the deprecation of ${name} 1.0.0` }).click();
  await expect(older.getByText("Deprecated")).toHaveCount(0);

  await page.goto(`/components/${component.id}/versions/1.1.0`);
  await page.getByRole("button", { name: `Delete ${name} 1.1.0 (move to recycle bin)` }).click();
  await page
    .getByRole("dialog", { name: `Delete ${name} 1.1.0` })
    .getByRole("button", { name: "Move to recycle bin" })
    .click();
  await expect(page).toHaveURL(new RegExp(`/components/${component.id}$`));
  await expect(page.getByText("Recycle bin: 1 item")).toBeVisible();
  await expect(page.getByRole("row").filter({ hasText: "latest" })).toContainText("1.0.0");

  await page.goto(`/recycle-bin?package=${encodeURIComponent(name)}`);
  await expect(page.getByRole("link", { name })).toBeVisible();
  await page.getByRole("button", { name: `Restore ${name} 1.1.0` }).click();
  await expect(page.getByText("The recycle bin is empty")).toBeVisible();

  await page.goto(`/components/${component.id}`);
  await expect(page.getByRole("link", { name: "1.1.0", exact: true }).first()).toBeVisible();
  await expect(page.getByText(/Recycle bin:/)).toHaveCount(0);
});
