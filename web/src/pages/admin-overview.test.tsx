import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

import { bucketUsage } from "./admin-overview";

const stats = (files: number, bytes: number) => ({ packages: 1, files, bytes, computed_at: "" });

describe("admin overview", () => {
  it("is the admin landing page", async () => {
    db.audit.push({
      occurred_at: "2026-12-31T11:00:00Z",
      actor: "bob",
      action: "upload",
      repository: "maven-releases",
      result: "failure",
    });
    const { router } = renderAt("/admin");
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeInTheDocument();
    expect(await screen.findByText("node-a")).toBeInTheDocument();
    expect(screen.getByText(/Set monitoring.grafana_url/)).toBeInTheDocument();
    const storage = (await screen.findByText("pkg-maven-hosted")).closest("tr")!;
    expect(within(storage).getByText("12")).toBeInTheDocument();
    expect(within(storage).getByText("2.0 KiB")).toBeInTheDocument();
    expect(await screen.findByText("storage unavailable")).toBeInTheDocument();
    expect(await screen.findByText("bob")).toBeInTheDocument();
    expect(await screen.findByText("git.example.com/team-a/")).toBeInTheDocument();
    expect(screen.getByText("requested by alice for team-a")).toBeInTheDocument();
    expect(
      db.requests.some((r) => r.path.startsWith("/api/v1/audit?") && r.path.includes("result=failure")),
    ).toBe(true);
    await userEvent.setup().click(screen.getAllByRole("link", { name: "View all" })[1]!);
    expect(router.state.location.pathname).toBe("/admin/audit");
    expect(router.state.location.search).toBe("?result=failure");
  });

  it("links the Grafana dashboards when configured", async () => {
    db.systemOverview = { ...db.systemOverview, grafana_url: "https://grafana.example.com" };
    renderAt("/admin");
    expect(await screen.findByRole("link", { name: "Storage" })).toHaveAttribute(
      "href",
      "https://grafana.example.com/d/packhouse-storage",
    );
  });

  it("adds up hosted repository stats per bucket", () => {
    const base = {
      format: "maven",
      url: "",
      visibility: "public",
      created_at: "",
      migration_state: "local",
    } as const;
    expect(
      bucketUsage([
        { ...base, name: "a", type: "hosted", bucket: "b1", stats: stats(1, 10) },
        { ...base, name: "b", type: "hosted", bucket: "b1", stats: stats(2, 20) },
        { ...base, name: "c", type: "hosted", bucket: "b2", stats: stats(1, 100) },
        { ...base, name: "d", type: "hosted", bucket: "b3" },
        { ...base, name: "e", type: "proxy", bucket: "b4", stats: stats(1, 1) },
      ]),
    ).toEqual([
      { bucket: "b2", repositories: ["c"], files: 1, bytes: 100 },
      { bucket: "b1", repositories: ["a", "b"], files: 3, bytes: 30 },
    ]);
  });
});
