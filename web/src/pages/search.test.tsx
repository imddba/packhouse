import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { asset, db } from "@/test/server";

const goAsset = (path: string, id: number) => ({
  ...asset(path, id),
  repository: "go-hosted",
  download_url: `/repository/go-hosted/${path}`,
});

describe("search and component", () => {
  it("searches by name and opens the component", async () => {
    const { router } = renderAt("/search");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Search term"), "demo");
    await user.click(screen.getByRole("button", { name: "Search" }));
    await waitFor(() => expect(router.state.location.search).toBe("?q=demo"));
    await user.click(await screen.findByRole("link", { name: "com.company.demo:demo-lib" }));
    expect(await screen.findByText(/<artifactId>demo-lib<\/artifactId>/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "demo-lib-1.0.0.jar" })).toHaveAttribute(
      "href",
      "/repository/maven-releases/com/company/demo/demo-lib/1.0.0/demo-lib-1.0.0.jar",
    );
  });

  it("searches by checksum and filters by repository", async () => {
    renderAt(`/search?q=${"a".repeat(64)}`);
    expect(await screen.findByRole("link", { name: "com.company.demo:demo-lib" })).toBeInTheDocument();
    expect(db.requests.some((r) => r.path.includes(`checksum=${"a".repeat(64)}`))).toBe(true);
    const user = userEvent.setup();
    await user.selectOptions(screen.getByLabelText("Repository"), "maven-releases");
    await waitFor(() =>
      expect(db.requests.some((r) => r.path.includes("repository=maven-releases"))).toBe(true),
    );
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

  it("deletes an asset after confirmation", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
    renderAt("/components/11");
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
  });

  it("shows go get for Go modules", async () => {
    db.component = {
      ...db.component,
      id: 11,
      repository: "go-hosted",
      format: "go",
      name: "git.example.com/team/Lib",
      namespace: "",
      latest_version: "v1.2.3",
      versions: [
        {
          version: "v1.2.3",
          status: "normal",
          published_by: "admin",
          published_at: "2026-12-31T10:00:00Z",
          assets: [
            goAsset("git.example.com/team/!lib/@v/v1.2.3.mod", 41),
            goAsset("git.example.com/team/!lib/@v/v1.2.3.zip", 42),
          ],
        },
      ],
    };
    renderAt("/components/11");
    expect(await screen.findByText("go get git.example.com/team/Lib@v1.2.3")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "git.example.com/team/Lib" })).toBeInTheDocument();
    expect(screen.getByText("go")).toBeInTheDocument();
    expect(screen.queryByText(/<dependency>/)).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "v1.2.3.zip" })).toHaveAttribute(
      "href",
      "/repository/go-hosted/git.example.com/team/!lib/@v/v1.2.3.zip",
    );
  });

  it("hides delete without permission and reports unknown components", async () => {
    db.component = {
      ...db.component,
      can_delete: false,
      versions: [{ ...db.component.versions[0]!, status: "deprecated" }],
    };
    const { unmount } = renderAt("/components/11");
    expect(await screen.findByText("deprecated")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Delete/ })).not.toBeInTheDocument();
    unmount();
    renderAt("/components/999");
    expect(await screen.findByRole("alert")).toHaveTextContent("Not found");
  });
});
