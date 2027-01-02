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

  it("shows descriptions, recommends groups and lists my permissions", async () => {
    db.repositories[0] = {
      ...db.repositories[0]!,
      description: "Team releases",
      can_write: true,
      can_delete: false,
      can_admin: false,
    };
    renderAt("/repositories");
    const hosted = (await screen.findByRole("link", { name: db.repositories[0]!.name })).closest("tr")!;
    expect(within(hosted).getByText("Team releases")).toBeInTheDocument();
    expect(within(hosted).getByText("Read · Write")).toBeInTheDocument();
    expect(within(hosted).queryByText("Recommended for installing")).not.toBeInTheDocument();
    const group = screen.getByRole("link", { name: "maven-public" }).closest("tr")!;
    expect(within(group).getByText("Recommended for installing")).toBeInTheDocument();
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
    expect(await screen.findByRole("alert")).toHaveTextContent("The service is temporarily unavailable");
  });
});
