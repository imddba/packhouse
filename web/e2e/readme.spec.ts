import { uniqueName } from "./support/env";
import { expect, test } from "./support/fixtures";

const README = [
  "# Portal README heading",
  "",
  "Some **bold** text and a [documentation link](https://example.com/docs).",
  "",
  "```js",
  "const answer = 42;",
  "```",
  "",
].join("\n");

test("renders the README of an npm package as HTML", async ({ page, registry }) => {
  const name = uniqueName("readme");
  await registry.publishNpm({ name, version: "1.2.3", description: "Package with a README", readme: README });
  const component = await registry.findComponent(name);

  await page.goto(`/components/${component.id}`);
  await expect(page.getByRole("heading", { name: "README (1.2.3)" })).toBeVisible();
  const readme = page.getByTestId("readme");
  await expect(readme.getByRole("heading", { name: "Portal README heading", level: 1 })).toBeVisible();
  await expect(readme.locator("strong")).toHaveText("bold");

  const link = readme.getByRole("link", { name: "documentation link" });
  await expect(link).toHaveAttribute("href", "https://example.com/docs");
  await expect(link).toHaveAttribute("rel", "nofollow noreferrer noopener");
  await expect(link).toHaveAttribute("target", "_blank");

  const code = readme.locator("pre > code");
  await expect(code).toHaveText("const answer = 42;");
  await expect(code).toHaveClass("language-js");
  await expect(readme).not.toContainText("```");
  await expect(readme).not.toContainText("**bold**");
});
