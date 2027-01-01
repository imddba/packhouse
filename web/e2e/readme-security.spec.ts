import { baseURL, uniqueName } from "./support/env";
import { expect, test } from "./support/fixtures";

const TRACKER = "portal-e2e-tracker.invalid";

const MALICIOUS_README = `# Malicious README

Plain benign text survives.

<script>window.__pwned = 1; alert(1)</script>

[markdown javascript link](javascript:window.__pwned=4)

<a href="javascript:window.__pwned=5;alert(5)">raw javascript link</a>

<a href="JaVaScRiPt:alert(5)">mixed case javascript link</a>

<img src=x onerror="window.__pwned=2;alert(2)">

<svg><script>window.__pwned=3;alert(3)</script></svg>

<svg onload="window.__pwned=6;alert(6)"><circle r="1"></circle></svg>

<iframe src="https://portal-e2e-frame.invalid/" srcdoc="<script>parent.__pwned=7;alert(7)</script>"></iframe>

![markdown http image](http://${TRACKER}/markdown.png)

<img src="http://${TRACKER}/raw.png" alt="raw http image">

![markdown data image](data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+)

<img src="data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+" alt="raw data image">

[markdown data link](data:text/html,<script>alert(8)</script>)

<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCg5KTwvc2NyaXB0Pg==">raw data link</a>

<a href="https://example.com/" onclick="window.__pwned=10;alert(10)">link with onclick</a>

<style>body { display: none !important }</style>

<p style="position:fixed;inset:0;background:red">styled paragraph</p>

<details open ontoggle="window.__pwned=11;alert(11)"><summary>toggle</summary>details body</details>

Final benign paragraph.
`;

const PWNED = "__pwned";

type Probe = { cspViolations?: string[] } & Record<string, unknown>;

for (const bypassCSP of [false, true]) {
  test.describe(
    bypassCSP ? "with the content security policy bypassed" : "with the content security policy",
    () => {
      test.use({ bypassCSP });

      test("renders a malicious README without running or loading injected content", async ({
        page,
        registry,
      }) => {
        const name = uniqueName("xss");
        await registry.publishNpm({
          name,
          version: "6.6.6",
          description: "Package with a malicious README",
          readme: MALICIOUS_README,
        });
        const component = await registry.findComponent(name);

        const dialogs: string[] = [];
        const pageErrors: string[] = [];
        const consoleErrors: string[] = [];
        const foreignRequests: string[] = [];
        const origin = new URL(baseURL).origin;
        page.on("dialog", (dialog) => {
          dialogs.push(`${dialog.type()}: ${dialog.message()}`);
          void dialog.dismiss();
        });
        page.on("pageerror", (error) => pageErrors.push(error.message));
        page.on("console", (message) => {
          if (message.type() === "error") consoleErrors.push(message.text());
        });
        page.on("request", (request) => {
          const url = new URL(request.url());
          if (url.protocol === "data:") return;
          if (url.origin !== origin || url.pathname.endsWith("/x")) foreignRequests.push(request.url());
        });
        await page.route(
          (url) => url.hostname.endsWith(".invalid"),
          (route) => route.abort(),
        );
        await page.addInitScript(() => {
          const probe = window as unknown as Probe;
          probe.cspViolations = [];
          document.addEventListener("securitypolicyviolation", (event) => {
            probe.cspViolations?.push(`${event.violatedDirective} ${event.blockedURI}`);
          });
        });

        await page.goto(`/components/${component.id}`);
        const readme = page.getByTestId("readme");
        await expect(readme.getByRole("heading", { name: "Malicious README", level: 1 })).toBeVisible();
        await expect(readme).toContainText("Plain benign text survives.");
        await expect(readme).toContainText("Final benign paragraph.");
        await expect(readme.getByText("styled paragraph")).toBeVisible();
        await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
        await page.waitForLoadState("networkidle");

        const unwrapped = [
          "markdown javascript link",
          "raw javascript link",
          "mixed case javascript link",
          "markdown data link",
          "raw data link",
        ];
        await Promise.all(
          unwrapped.flatMap((text) => [
            expect(readme.getByText(text, { exact: true })).toBeVisible(),
            expect(readme.getByRole("link", { name: text })).toHaveCount(0),
          ]),
        );
        await expect(readme.getByText("markdown http image", { exact: true })).toBeVisible();
        await expect(readme.getByText("markdown data image", { exact: true })).toBeVisible();

        const safeLink = readme.getByRole("link", { name: "link with onclick" });
        await expect(safeLink).toHaveAttribute("href", "https://example.com/");
        await expect(safeLink).toHaveAttribute("rel", "nofollow noreferrer noopener");
        await expect(safeLink).toHaveAttribute("target", "_blank");

        const dom = await readme.evaluate((root) => {
          const elements = [...root.querySelectorAll("*")];
          return {
            tags: [...new Set(elements.map((e) => e.localName))].sort(),
            handlers: elements.flatMap((e) =>
              [...e.attributes]
                .filter((a) => a.name.toLowerCase().startsWith("on"))
                .map((a) => `${e.localName}[${a.name}]`),
            ),
            styled: elements.filter((e) => e.hasAttribute("style")).map((e) => e.localName),
            hrefs: [...root.querySelectorAll("[href]")].map((e) => e.getAttribute("href") ?? ""),
            sources: [...root.querySelectorAll("[src], [srcdoc], [data], [action], [formaction]")].map(
              (e) => e.outerHTML,
            ),
            images: [...root.querySelectorAll("img")].map((img) => ({
              alt: img.getAttribute("alt"),
              src: img.getAttribute("src"),
            })),
          };
        });
        for (const tag of [
          "script",
          "iframe",
          "svg",
          "style",
          "object",
          "embed",
          "form",
          "input",
          "link",
          "meta",
        ]) {
          expect(dom.tags, `README must not contain <${tag}>`).not.toContain(tag);
        }
        expect(dom.handlers).toEqual([]);
        expect(dom.styled).toEqual([]);
        expect(dom.hrefs).toEqual(["https://example.com/"]);
        expect(dom.hrefs.filter((h) => /^\s*(javascript|data):/i.test(h))).toEqual([]);
        expect(dom.sources).toEqual([]);
        expect(dom.images).toEqual([
          { alt: "raw http image", src: null },
          { alt: "raw data image", src: null },
        ]);

        const pageState = await page.evaluate(() => ({
          iframes: document.querySelectorAll("iframe").length,
          svgScripts: document.querySelectorAll("svg script").length,
          bodyVisible: getComputedStyle(document.body).display !== "none",
        }));
        expect(pageState).toEqual({ iframes: 0, svgScripts: 0, bodyVisible: true });

        const probe = await page.evaluate((key) => {
          const w = window as unknown as Probe;
          return { pwned: w[key] ?? null, violations: w.cspViolations ?? [] };
        }, PWNED);
        expect(probe.pwned).toBeNull();
        expect(probe.violations).toEqual([]);
        expect(dialogs).toEqual([]);
        expect(pageErrors).toEqual([]);
        expect(consoleErrors.filter((text) => !text.startsWith("Failed to load resource"))).toEqual([]);
        expect(foreignRequests).toEqual([]);
      });
    },
  );
}
