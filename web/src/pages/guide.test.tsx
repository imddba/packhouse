import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { getI18n } from "react-i18next";

import type { Repository } from "@/api/client";
import { formats } from "@/formats";
import { LANGUAGES } from "@/i18n";
import { renderAt } from "@/test/render";
import { db } from "@/test/server";

const flat = (s: string) => s.replace(/\s+/g, " ").trim();

const npmRepo = (name: string, type: Repository["type"], extra: Partial<Repository> = {}): Repository => ({
  name,
  format: "npm",
  type,
  url: `http://localhost:8080/repository/${name}/`,
  visibility: "public",
  can_write: true,
  can_admin: true,
  migration_state: "local",
  created_at: "2026-12-31T10:00:00Z",
  ...extra,
});

function addNpm() {
  db.systemInfo.formats = ["maven", "go", "npm"];
  db.repositories.push(
    npmRepo("npm-hosted", "hosted", { write_policy: "deny_redeploy" }),
    npmRepo("npm-proxy", "proxy", { can_write: false }),
    npmRepo("npm-group", "group", { members: ["npm-hosted", "npm-proxy"], write_member: "npm-hosted" }),
  );
}

function sectionIds(container: HTMLElement): string[] {
  return [...container.querySelectorAll("article section[id]")].map((s) => s.id);
}

function code(text: string) {
  return screen.findByText((_, el) => el?.tagName === "PRE" && flat(el.textContent ?? "") === flat(text));
}

describe("user guide", () => {
  it("links the guide from the main navigation", async () => {
    renderAt("/repositories");
    const link = await screen.findByRole("link", { name: "User guide" });
    expect(link).toHaveAttribute("href", "/guide");
  });

  it("renders the overview with stable anchors and links to every format", async () => {
    const { container } = renderAt("/guide");
    expect(await screen.findByRole("heading", { level: 1, name: "User guide" })).toBeInTheDocument();
    expect(sectionIds(container)).toEqual([
      "formats",
      "repositories",
      "tokens",
      "namespaces",
      "immutability",
      "search",
      "readme",
      "help",
    ]);
    const formatsSection = container.querySelector("section#formats") as HTMLElement;
    expect(await within(formatsSection).findByRole("link", { name: /Maven/ })).toHaveAttribute(
      "href",
      "/guide/maven",
    );
    expect(within(formatsSection).getByRole("link", { name: /Go/ })).toHaveAttribute("href", "/guide/go");
    expect(screen.getByText(/Never commit a token/)).toBeInTheDocument();
    expect(screen.getByText("pkg_")).toHaveProperty("tagName", "CODE");
    const namespaces = container.querySelector("section#namespaces") as HTMLElement;
    expect(within(namespaces).getByRole("link", { name: "Namespaces" })).toHaveAttribute(
      "href",
      "/namespaces",
    );
    const toc = screen.getByRole("navigation", { name: "On this page" });
    expect(within(toc).getByRole("link", { name: "Access tokens" })).toHaveAttribute("href", "/guide#tokens");
  });

  it("renders the Maven guide with snippets for the group and the hosted repositories", async () => {
    const { container } = renderAt("/guide/maven");
    expect(await screen.findByRole("heading", { level: 1, name: "Maven user guide" })).toBeInTheDocument();
    expect(sectionIds(container)).toEqual([
      "repositories",
      "install",
      "publish",
      "upload",
      "metadata",
      "clients",
      "errors",
      "notes",
    ]);
    const settings = await screen.findByText(/<mirrorOf>\*<\/mirrorOf>/);
    expect(settings).toHaveTextContent("<url>http://localhost/repository/maven-public/</url>");
    const deploy = screen.getByText(/<distributionManagement>/);
    expect(deploy).toHaveTextContent(
      "<repository> <id>packhouse</id> <url>http://localhost/repository/maven-releases/</url>",
    );
    expect(deploy).toHaveTextContent(
      "<snapshotRepository> <id>packhouse</id> <url>http://localhost/repository/maven-snapshots/</url>",
    );
    expect(
      screen.getByText(/url = uri\("http:\/\/localhost\/repository\/maven-public\/"\)/),
    ).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "3.6.3" })).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "409 Conflict" })).toBeInTheDocument();
    expect(
      screen.queryByText(/You cannot see a hosted repository with the snapshot/),
    ).not.toBeInTheDocument();
  });

  it("fills the snippets from the selected repositories", async () => {
    renderAt("/guide/maven");
    const install = await screen.findByRole("combobox", { name: "Install from" });
    await waitFor(() => expect(install).toHaveValue("maven-public"));
    expect(
      within(install)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual([
      "maven-public (Group)",
      "maven-releases (Hosted)",
      "maven-snapshots (Hosted)",
      "maven-central (Proxy)",
    ]);
    const publish = screen.getByRole("combobox", { name: "Publish to" });
    expect(publish).toHaveValue("maven-releases");
    expect(
      within(publish)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["maven-releases (Hosted)", "maven-snapshots (Hosted)", "maven-public (Group)"]);
    await userEvent.selectOptions(install, "maven-central");
    expect(screen.getByText(/<mirrorOf>\*<\/mirrorOf>/)).toHaveTextContent(
      "<url>http://localhost/repository/maven-central/</url>",
    );
    expect(screen.getAllByText("http://localhost/repository/maven-central/").length).toBeGreaterThan(0);
  });

  it("renders the Go guide with GONOSUMDB from the group members", async () => {
    const { container } = renderAt("/guide/go");
    expect(
      await code(
        "go env -w GOPROXY=http://localhost:8080/repository/go-group/ go env -w GONOSUMDB=git.example.com/team,git.example.com/infra",
      ),
    ).toBeInTheDocument();
    expect(await code("machine localhost login admin password <token>")).toBeInTheDocument();
    expect(screen.getByText(/packhouse go-publish/, { selector: "pre" })).toHaveTextContent(
      "--repository http://localhost:8080/repository/go-hosted/",
    );
    expect(screen.getByText(/curl -fsS/, { selector: "pre" })).toHaveTextContent(
      "http://localhost:8080/repository/go-hosted/git.example.com/team/lib/@v/v1.2.3.mod",
    );
    expect(await screen.findByText(/curl -fLo packhouse/, { selector: "pre" })).toHaveTextContent(
      "http://localhost/downloads/packhouse-$(go env GOOS)-$(go env GOARCH)",
    );
    expect(sectionIds(container)).toContain("metadata");
    expect(screen.getByRole("cell", { name: "1.21" })).toBeInTheDocument();
  });

  it("asks the platform team for the binary when the server offers no download", async () => {
    db.systemInfo = { ...db.systemInfo, downloads: [] };
    renderAt("/guide/go");
    expect(await screen.findByText(/offers no build of the packhouse binary/)).toBeInTheDocument();
    expect(screen.queryByText(/curl -fLo packhouse/)).not.toBeInTheDocument();
  });

  it("escapes upper-case letters in the Go curl snippet", async () => {
    const hosted = db.repositories.find((r) => r.name === "go-hosted")!;
    hosted.allowed_names = ["github.com/Team/*"];
    renderAt("/guide/go");
    const publish = await screen.findByRole("combobox", { name: "Publish to" });
    await waitFor(() => expect(publish).toHaveValue("go-hosted"));
    expect(await screen.findByText(/curl -fsS/, { selector: "pre" })).toHaveTextContent(
      "go-hosted/github.com/!team/lib/@v/v1.2.3.zip",
    );
  });

  it("renders the npm guide with an auth line for the publish repository", async () => {
    addNpm();
    const { container } = renderAt("/guide/npm");
    expect(
      await code(
        "registry=http://localhost:8080/repository/npm-group/ //localhost:8080/repository/npm-group/:_authToken=${PKG_TOKEN}",
      ),
    ).toBeInTheDocument();
    expect(
      await code(
        "registry=http://localhost:8080/repository/npm-group/ //localhost:8080/repository/npm-group/:_authToken=${PKG_TOKEN} //localhost:8080/repository/npm-hosted/:_authToken=${PKG_TOKEN}",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText(/"publishConfig"/)).toHaveTextContent(
      '"registry": "http://localhost:8080/repository/npm-hosted/"',
    );
    expect(sectionIds(container)).toContain("commands");
    expect(screen.getByRole("cell", { name: "npm dist-tag add / rm / ls" })).toBeInTheDocument();
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Publish to" }), "npm-group");
    expect(screen.queryByText(/npm-hosted\/:_authToken/)).not.toBeInTheDocument();
  });

  it("falls back to the default repository names when none is visible", async () => {
    db.systemInfo.formats = ["maven", "go", "npm"];
    renderAt("/guide/npm");
    expect(await screen.findByText(/You cannot see any repository of this format/)).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Install from" })).toBeDisabled();
    expect(screen.getAllByText(`${window.location.origin}/repository/npm-group/`).length).toBeGreaterThan(0);
    expect(screen.getByText(/"publishConfig"/)).toHaveTextContent(
      `${window.location.origin}/repository/npm-hosted/`,
    );
  });

  it("shows a generic guide for formats without one", async () => {
    db.systemInfo.formats = ["maven", "cargo"];
    db.repositories.push({
      ...db.repositories.find((r) => r.name === "go-group")!,
      name: "cargo-group",
      format: "cargo",
      url: "http://localhost/repository/cargo-group/",
    });
    const { container } = renderAt("/guide/cargo");
    expect(await screen.findByRole("heading", { level: 1, name: "cargo user guide" })).toBeInTheDocument();
    expect(await screen.findByText(/This format has no dedicated guide yet/)).toBeInTheDocument();
    expect(sectionIds(container)).toEqual(["repositories", "install"]);
    expect(screen.getByRole("link", { name: "cargo" })).toHaveAttribute("href", "/guide/cargo");
  });

  it("scrolls to the section named in the address", async () => {
    const scroll = vi.fn<(arg?: boolean | ScrollIntoViewOptions) => void>();
    Element.prototype.scrollIntoView = scroll;
    renderAt("/guide/maven#publish");
    await waitFor(() => expect(scroll).toHaveBeenCalled());
    expect(scroll.mock.contexts[0]).toHaveProperty("id", "publish");
  });

  it("links the component page to the install section of its format", async () => {
    renderAt("/components/11");
    await screen.findByRole("heading", { level: 1, name: "com.company.demo:demo-lib" });
    expect(screen.getAllByRole("link", { name: "User guide" }).map((l) => l.getAttribute("href"))).toEqual([
      "/guide",
      "/guide/maven#install",
    ]);
  });

  it("links the repository setup panel to the matching section", async () => {
    renderAt("/repositories/maven-releases");
    await screen.findByText(/<distributionManagement>/);
    expect(screen.getAllByRole("link", { name: "User guide" }).map((l) => l.getAttribute("href"))).toContain(
      "/guide/maven#publish",
    );
  });

  it("links a group's setup panel to the install section", async () => {
    renderAt("/repositories/go-group");
    await screen.findByText(/go env -w GOPROXY/);
    expect(screen.getAllByRole("link", { name: "User guide" }).map((l) => l.getAttribute("href"))).toContain(
      "/guide/go#install",
    );
  });

  it("has every guide string in every language", () => {
    const i18n = getI18n();
    for (const lng of LANGUAGES) {
      for (const format of Object.values(formats)) {
        const guide = format.guide;
        expect(guide).toBeDefined();
        const keys = [guide!.summaryKey, ...guide!.sections.map((s) => s.titleKey)];
        for (const key of keys) {
          expect({ lng, key, exists: i18n.exists(key, { lng }) }).toEqual({ lng, key, exists: true });
        }
      }
    }
  });
});
