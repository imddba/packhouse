import { uniqueName } from "./support/env";
import { expect, test } from "./support/fixtures";
import { npmTarball } from "./support/tarball";

test("detects an npm tarball, lists npm repositories and shows the uploaded package", async ({ page }) => {
  const name = uniqueName("upload");
  const file = "portal-upload-2.0.0.tgz";
  const buffer = npmTarball({
    name,
    version: "2.0.0",
    description: "Package uploaded from the portal",
    readme: "# Uploaded README\n\nUploaded through the browser.\n",
  });

  await page.goto("/upload");
  await expect(page.getByRole("heading", { name: "Upload a package", level: 1 })).toBeVisible();
  await expect(page.getByRole("combobox", { name: "Target repository", exact: true })).toHaveCount(0);
  const input = page.getByLabel("Select files to upload", { exact: true });
  await input.setInputFiles({ name: file, mimeType: "application/gzip", buffer });
  await expect(page.getByText("Detected format: npm.")).toBeVisible();
  const target = page.getByRole("combobox", { name: "Target repository", exact: true });
  await expect(target.locator("option", { hasText: /maven|go-/ })).toHaveCount(0);
  await target.selectOption("npm-hosted");
  await expect(page.getByText(file, { exact: true }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: `Remove ${file}` })).toBeVisible();

  await page.getByRole("button", { name: "Upload", exact: true }).click();
  const done = page.getByRole("alert").filter({ hasText: "Uploaded 1 file to npm-hosted" });
  await expect(done).toBeVisible();
  await expect(done).toContainText(`${name.slice(name.indexOf("/") + 1)}-2.0.0.tgz`);

  await done.getByRole("link", { name: "View package" }).click();
  await expect(page).toHaveURL((url) => url.pathname === "/search" && url.searchParams.get("q") === name);
  await page.getByRole("link", { name, exact: true }).click();
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  await expect(page.getByText("Package uploaded from the portal").first()).toBeVisible();
  await expect(page.getByTestId("readme").getByRole("heading", { name: "Uploaded README" })).toBeVisible();
});
