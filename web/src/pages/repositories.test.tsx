import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, err, http, server } from "@/test/server";

describe("repositories", () => {
  it("lists repositories with their client URLs", async () => {
    renderAt("/repositories");
    const link = await screen.findByRole("link", { name: "maven-releases" });
    expect(link).toHaveAttribute("href", "/repositories/maven-releases");
    expect(screen.getByText("http://localhost/repository/maven-public/")).toBeInTheDocument();
    expect(screen.getAllByText("Hosted").length).toBeGreaterThan(0);
  });

  it("shows an empty state", async () => {
    db.repositories = [];
    renderAt("/repositories");
    expect(await screen.findByText("No visible repositories")).toBeInTheDocument();
  });

  it("browses directories and shows the deploy snippet for hosted repositories", async () => {
    renderAt("/repositories/maven-releases");
    expect(await screen.findByText("Client setup")).toBeInTheDocument();
    expect(screen.getByText(/<distributionManagement>/)).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "com/" }));
    const file = await screen.findByRole("link", { name: "demo.jar" });
    expect(file).toHaveAttribute("href", "/repository/maven-releases/com/demo.jar");
    expect(screen.getByText("2.0 KiB")).toBeInTheDocument();
    const crumbs = screen.getAllByRole("link", { name: "com" });
    expect(crumbs.length).toBeGreaterThan(0);
    expect(screen.getAllByRole("link", { name: "Upload" })).toHaveLength(2);
  });

  it("marks hosted repositories without the upstream name check", async () => {
    db.repositories[0]!.upstream_name_check = false;
    renderAt("/repositories/maven-releases");
    expect(await screen.findByText("Upstream name check off")).toBeInTheDocument();
  });

  it("shows the settings snippet for group repositories", async () => {
    renderAt("/repositories/maven-public");
    expect(await screen.findByText(/<mirrorOf>\*<\/mirrorOf>/)).toBeInTheDocument();
    expect(screen.getByText("maven-releases → maven-central")).toBeInTheDocument();
    expect(screen.getByText("Group members")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "maven-central" })).toHaveAttribute(
      "href",
      "/repositories/maven-central",
    );
    expect(screen.queryByText("Empty directory")).not.toBeInTheDocument();
  });

  it("shows proxy upstream and an empty directory", async () => {
    renderAt("/repositories/maven-central");
    expect(await screen.findByText("https://repo1.maven.org/maven2/")).toBeInTheDocument();
    expect(await screen.findByText("Empty directory")).toBeInTheDocument();
  });

  it("supports paging when browsing", async () => {
    server.use(
      http.get("*/api/v1/repositories/:name/browse", ({ request }) => {
        const cursor = new URL(request.url).searchParams.get("cursor");
        return Response.json(
          cursor
            ? { items: [{ name: "b", path: "b", is_dir: true }] }
            : { items: [{ name: "a", path: "a", is_dir: true }], next_cursor: "n1" },
        );
      }),
    );
    renderAt("/repositories/maven-releases");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: "b/" })).toBeInTheDocument();
  });

  it("shows the Go client setup for a hosted Go repository", async () => {
    renderAt("/repositories/go-hosted");
    expect(
      await screen.findByText(
        "go env -w GOPROXY=http://localhost:8080/repository/go-hosted/ go env -w GONOSUMDB=git.example.com/team,git.example.com/infra",
        { normalizer: (s) => s.replace(/\s+/g, " ").trim() },
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/<distributionManagement>/)).not.toBeInTheDocument();
    expect(await screen.findByText(/point GOPROXY at the group go-group/)).toBeInTheDocument();
    expect(screen.getByText(/GOPROXY must list only this platform/)).toBeInTheDocument();
    expect(screen.getByText(/GOPRIVATE or GONOPROXY/)).toBeInTheDocument();
    expect(await screen.findByText("machine localhost login admin password <token>")).toBeInTheDocument();
    expect(screen.getByText(/packhouse go-publish/)).toHaveTextContent(
      "--repository http://localhost:8080/repository/go-hosted/",
    );
    expect(screen.queryByText(/Replace git.example.com/)).not.toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Upload" })).toHaveLength(2);
  });

  it("derives GONOSUMDB from the hosted members of a Go group", async () => {
    renderAt("/repositories/go-group");
    expect(
      await screen.findByText(/GONOSUMDB=git\.example\.com\/team,git\.example\.com\/infra/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/point GOPROXY at the group/)).not.toBeInTheDocument();
    expect(screen.getByText(/packhouse go-publish/)).toHaveTextContent("go-group");
  });

  it("uses a placeholder prefix for a Go proxy and hides publishing", async () => {
    db.session = null;
    renderAt("/repositories/go-proxy");
    expect(await screen.findByText(/GONOSUMDB=git\.example\.com$/m)).toBeInTheDocument();
    expect(
      screen.getByText(/Replace git.example.com with your internal module prefixes/),
    ).toBeInTheDocument();
    expect(screen.getByText("machine localhost login token password <token>")).toBeInTheDocument();
    expect(screen.queryByText(/packhouse go-publish/)).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Upload" })).not.toBeInTheDocument();
  });

  it("reports a missing repository", async () => {
    renderAt("/repositories/nope");
    expect(await screen.findByRole("alert")).toHaveTextContent("Not found");
  });

  it("copies the repository URL", async () => {
    const user = userEvent.setup();
    renderAt("/repositories");
    const row = (await screen.findByRole("link", { name: "maven-public" })).closest("tr") as HTMLElement;
    await user.click(within(row).getByRole("button", { name: "Copy" }));
    await waitFor(async () =>
      expect(await navigator.clipboard.readText()).toBe("http://localhost/repository/maven-public/"),
    );
  });

  it("shows server errors", async () => {
    server.use(http.get("*/api/v1/repositories", () => err(503, "unavailable", "down")));
    renderAt("/repositories");
    expect(await screen.findByRole("alert")).toHaveTextContent("Service temporarily unavailable");
  });
});
