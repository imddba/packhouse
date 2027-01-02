import { uniqueName } from "./support/env";
import { expect, test } from "./support/fixtures";
import { npmTarball } from "./support/tarball";

test("uploads an npm tarball through the portal and shows the package", async ({ page }) => {
  const name = uniqueName("upload");
  const file = "portal-upload-2.0.0.tgz";
  const buffer = npmTarball({
    name,
    version: "2.0.0",
    description: "Package uploaded from the portal",
    readme: "# Uploaded README\n\nUploaded through the browser.\n",
  });

  await page.goto("/upload");
  await expect(page.getByRole("heading", { name: "Upload a component", level: 1 })).toBeVisible();
  await page.getByRole("combobox", { name: "Target repository", exact: true }).selectOption("npm-hosted");
  const input = page.getByLabel("Package tarball (.tgz)", { exact: true });
  await input.setInputFiles({ name: file, mimeType: "application/gzip", buffer });
  await expect(page.getByText(file, { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: `Remove ${file}` })).toBeVisible();

  await page.getByRole("button", { name: "Upload", exact: true }).click();
  const done = page.getByRole("alert").filter({ hasText: "Uploaded 1 file to npm-hosted" });
  await expect(done).toBeVisible();
  await expect(done).toContainText(`${name.slice(name.indexOf("/") + 1)}-2.0.0.tgz`);

  await done.getByRole("link", { name: "View component" }).click();
  await expect(page).toHaveURL((url) => url.pathname === "/search" && url.searchParams.get("q") === name);
  await page.getByRole("link", { name, exact: true }).click();
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  await expect(page.getByText("Package uploaded from the portal").first()).toBeVisible();
  await expect(page.getByTestId("readme").getByRole("heading", { name: "Uploaded README" })).toBeVisible();
});
