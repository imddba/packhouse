import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, http, HttpResponse, server } from "@/test/server";

describe("search", () => {
  it("searches by name and opens the component", async () => {
    const { router } = renderAt("/search");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Search term"), "demo");
    await user.click(screen.getByRole("button", { name: "Search" }));
    await waitFor(() => expect(router.state.location.search).toBe("?q=demo"));
    expect(await screen.findByText("Demo library")).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "7" })).toBeInTheDocument();
    await user.click(screen.getByRole("link", { name: "com.company.demo:demo-lib" }));
    expect(await screen.findByText(/<artifactId>demo-lib<\/artifactId>/)).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/components/11");
  });

  it("marks cached proxy packages and explains an empty proxy", async () => {
    server.use(
      http.get("*/api/v1/components", ({ request }) =>
        new URL(request.url).searchParams.get("repository") === "maven-central"
          ? HttpResponse.json({ items: [] })
          : HttpResponse.json({
              items: [{ ...db.components[0]!, id: 70, repository: "maven-central", cached: true }],
            }),
      ),
    );
    const { unmount } = renderAt("/search?q=demo");
    const row = (await screen.findByRole("link", { name: "com.company.demo:demo-lib" })).closest("tr")!;
    expect(within(row).getByText("cached")).toBeInTheDocument();
    expect(screen.getByText(/packages cached by proxy repositories/)).toBeInTheDocument();
    unmount();
    renderAt("/search?repository=maven-central");
    expect(await screen.findByText(/Nothing cached by maven-central matches/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Browse maven-central" })).toHaveAttribute(
      "href",
      "/repositories/maven-central",
    );
  });

  it("shows where a cached package comes from and hides actions that do not apply", async () => {
    server.use(
      http.get("*/api/v1/components/:id", () =>
        HttpResponse.json({
          ...db.component,
          repository: "maven-central",
          cached: true,
          upstream_url: "https://repo.example.com/maven2",
        }),
      ),
    );
    renderAt(`/components/${db.component.id}`);
    expect(await screen.findByText("https://repo.example.com/maven2")).toBeInTheDocument();
    expect(screen.getByText(/cached from the upstream/)).toBeInTheDocument();
    expect(screen.getAllByText("cached").length).toBeGreaterThan(0);
    expect(screen.queryByLabelText(/More actions for/)).not.toBeInTheDocument();
  });

  it("searches by checksum and filters by repository, format and sort order", async () => {
    renderAt(`/search?q=${"a".repeat(64)}`);
    expect(await screen.findByRole("link", { name: "com.company.demo:demo-lib" })).toBeInTheDocument();
    expect(db.requests.some((r) => r.path.includes(`checksum=${"a".repeat(64)}`))).toBe(true);
    const user = userEvent.setup();
    const repository = screen.getByLabelText("Repository");
    expect(within(repository).getByRole("option", { name: "maven-public (group)" })).toBeInTheDocument();
    await user.selectOptions(repository, "maven-public");
    await waitFor(() =>
      expect(db.requests.some((r) => r.path.includes("repository=maven-public"))).toBe(true),
    );
    await user.selectOptions(screen.getByLabelText("Format"), "maven");
    await waitFor(() => expect(db.requests.some((r) => r.path.includes("format=maven"))).toBe(true));
    expect(within(repository).queryByRole("option", { name: "go-hosted" })).not.toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Sort by"), "downloads");
    await waitFor(() => expect(db.requests.some((r) => r.path.includes("sort=downloads"))).toBe(true));
  });

  it("shows an empty result and loads more pages", async () => {
    const { unmount } = renderAt("/search?q=nothing");
    expect(await screen.findByText("No matching packages")).toBeInTheDocument();
    unmount();
    renderAt("/search?q=many");
    expect(await screen.findByRole("link", { name: "many:first" })).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: "many:second" })).toBeInTheDocument();
  });
});

describe("component page", () => {
  it("shows metadata, the README, usage for every tool and the tags", async () => {
    renderAt("/components/11");
    expect(await screen.findByRole("heading", { name: "com.company.demo:demo-lib" })).toBeInTheDocument();
    expect(screen.getAllByText("Demo library")[0]).toBeInTheDocument();
    expect(screen.getByText("Apache-2.0")).toBeInTheDocument();
    const homepage = screen.getByRole("link", { name: "https://demo.example.com/" });
    expect(homepage).toHaveAttribute("rel", "noopener noreferrer nofollow");
    expect(homepage).toHaveAttribute("target", "_blank");
    expect(screen.getByRole("link", { name: "https://git.example.com/demo/lib" })).toBeInTheDocument();
    expect(screen.getByText("Author")).toBeInTheDocument();
    expect(screen.getByText("Ann Lee <ann@example.com>")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "logging" })).toHaveAttribute("href", "/search?q=logging");
    const readme = screen.getByTestId("readme");
    expect(within(readme).getByRole("heading", { name: "Demo 1.0.0" })).toHaveAttribute("id", "readme-demo");
    expect(within(readme).getByRole("link", { name: "docs" })).toHaveAttribute(
      "rel",
      "nofollow noreferrer noopener",
    );
    expect(screen.getByText(/only its beginning is shown/)).toBeInTheDocument();
    const usage = screen.getByRole("heading", { name: "Dependency" });
    expect(usage.compareDocumentPosition(readme) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText("2 dependencies")).toBeInTheDocument();
    expect(screen.getByText("test")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "1.1.0-rc.1" })).toHaveAttribute(
      "href",
      "/components/11/versions/1.1.0-rc.1",
    );
    const user = userEvent.setup();
    expect(screen.getByRole("tab", { name: "Maven" })).toHaveAttribute("aria-selected", "true");
    await user.click(screen.getByRole("tab", { name: "Gradle (Kotlin)" }));
    expect(screen.getByText('implementation("com.company.demo:demo-lib:1.0.0")')).toBeInTheDocument();
    await user.click(screen.getByRole("tab", { name: "Gradle (Groovy)" }));
    expect(screen.getByText("implementation 'com.company.demo:demo-lib:1.0.0'")).toBeInTheDocument();
  });

  it("pages through the versions with their notices", async () => {
    renderAt("/components/11");
    expect(await screen.findByText("2 versions")).toBeInTheDocument();
    const [table] = await screen.findAllByRole("table");
    expect(within(table!).getByRole("link", { name: "1.0.0" })).toHaveAttribute(
      "href",
      "/components/11/versions/1.0.0",
    );
    expect(within(table!).queryByRole("link", { name: "0.9.0" })).not.toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: "0.9.0" })).toBeInTheDocument();
    expect(screen.getByText("Deprecated")).toHaveAttribute("title", "use 1.x");
    expect(screen.queryByText("deprecated")).not.toBeInTheDocument();
  });

  it("shows the deprecation banner and hides empty sections", async () => {
    db.component = {
      ...db.component,
      tags: {},
      details: {
        ...db.component.details!,
        deprecated: "moved to demo-core",
        readme_html: "",
        homepage: "javascript:alert(1)",
        dependencies: [],
        keywords: undefined,
        authors: [],
      },
    };
    renderAt("/components/11");
    expect(await screen.findByText("moved to demo-core")).toBeInTheDocument();
    expect(screen.queryByTestId("readme")).not.toBeInTheDocument();
    expect(screen.queryByText("Homepage")).not.toBeInTheDocument();
    expect(screen.queryByText("Distribution tags")).not.toBeInTheDocument();
    expect(screen.queryByText(/dependencies/)).not.toBeInTheDocument();
    expect(screen.queryByText("Keywords")).not.toBeInTheDocument();
    expect(screen.queryByText("Author")).not.toBeInTheDocument();
  });

  it("shows go get for Go modules", async () => {
    db.component = {
      ...db.component,
      repository: "go-hosted",
      format: "go",
      name: "git.example.com/team/Lib",
      namespace: "",
      latest_version: "v1.2.3",
      details: undefined,
    };
    renderAt("/components/11");
    expect(await screen.findByText("go get git.example.com/team/Lib@v1.2.3")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "git.example.com/team/Lib" })).toBeInTheDocument();
    expect(screen.getByText("go")).toBeInTheDocument();
    expect(screen.queryByRole("tab")).not.toBeInTheDocument();
    expect(screen.queryByText(/<dependency>/)).not.toBeInTheDocument();
  });

  it("reports unknown components and version list failures", async () => {
    const { unmount } = renderAt("/components/999");
    expect(await screen.findByRole("alert")).toHaveTextContent("Not found");
    unmount();
    server.use(http.get("*/api/v1/components/:id/versions", () => HttpResponse.json({ items: [] })));
    renderAt("/components/11");
    expect(await screen.findByText("No versions")).toBeInTheDocument();
  });
});

describe("version page", () => {
  it("lists the files, README and usage of the version", async () => {
    renderAt("/components/11/versions/1.0.0");
    expect(
      await screen.findByRole("heading", { name: "com.company.demo:demo-lib 1.0.0" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "demo-lib-1.0.0.jar" })).toHaveAttribute(
      "href",
      "/repository/maven-releases/com/company/demo/demo-lib/1.0.0/demo-lib-1.0.0.jar",
    );
    expect(screen.getByText("1 file")).toBeInTheDocument();
    expect(screen.getByText("latest")).toBeInTheDocument();
    expect(screen.getByText("1.0 KiB")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Demo 1.0.0" })).toBeInTheDocument();
    expect(screen.getByText(/<version>1.0.0<\/version>/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "com.company.demo:demo-lib" })).toHaveAttribute(
      "href",
      "/components/11",
    );
  });

  it("shows the notice of a deprecated version and the file limit", async () => {
    renderAt("/components/11/versions/0.9.0");
    expect(await screen.findByText("use 1.x")).toBeInTheDocument();
    expect(screen.getByText(/Only the first files are listed/)).toBeInTheDocument();
    expect(screen.queryByTestId("readme")).not.toBeInTheDocument();
    expect(screen.getByText(/0\.9\.0/, { selector: "pre" })).toBeInTheDocument();
  });

  it("labels a notice kind the portal does not know yet", async () => {
    db.versions = db.versions.map((v) =>
      v.notice ? { ...v, notice: { kind: "quarantined", message: "under review" } } : v,
    );
    renderAt("/components/11/versions/0.9.0");
    expect(await screen.findByText("under review")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Notice");
    expect(screen.getByText("Notice", { selector: "[title]" })).toHaveAttribute("title", "under review");
  });

  it("deletes an asset after confirmation and reports unknown versions", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
    const { unmount } = renderAt("/components/11/versions/1.0.0");
    const user = userEvent.setup();
    const button = await screen.findByRole("button", { name: "Delete demo-lib-1.0.0.jar" });
    await user.click(button);
    expect(db.requests.some((r) => r.method === "DELETE")).toBe(false);
    await user.click(button);
    await waitFor(() =>
      expect(
        db.requests.some(
          (r) => r.method === "DELETE" && r.path === "/api/v1/repositories/maven-releases/assets/21",
        ),
      ).toBe(true),
    );
    expect(confirm).toHaveBeenCalledTimes(2);
    unmount();
    server.use(
      http.get("*/api/v1/components/:id/versions/:version", () =>
        HttpResponse.json(
          { code: "not_found", message: "version not found", request_id: "r" },
          { status: 404 },
        ),
      ),
    );
    renderAt("/components/11/versions/9.9.9");
    expect(
      await screen.findByRole("heading", { name: "com.company.demo:demo-lib 9.9.9" }),
    ).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("Not found");
  });

  it("reports unknown components", async () => {
    renderAt("/components/999/versions/1.0.0");
    expect(await screen.findByRole("alert")).toHaveTextContent("Not found");
  });
});
