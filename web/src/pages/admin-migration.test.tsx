import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

function requestsTo(method: string, path: string) {
  return db.requests.filter((r) => r.method === method && r.path === path);
}

function tile(label: string) {
  return screen.getByText(label, { selector: "dt" }).nextElementSibling;
}

describe("migration job detail", () => {
  it("shows progress, settings and per-repository counters", async () => {
    renderAt("/admin/migrations/2");
    expect(await screen.findByRole("heading", { name: /nightly/ })).toBeInTheDocument();
    expect(screen.getByText("Refreshing automatically while the job runs.")).toBeInTheDocument();
    expect(screen.getByText("Now migrating releases")).toBeInTheDocument();
    expect(tile("Listed")).toHaveTextContent("120");
    expect(tile("Imported")).toHaveTextContent("80");
    expect(tile("Derived")).toHaveTextContent("30");
    expect(tile("Size")).toHaveTextContent("3.0 MiB");
    expect(tile("Nexus URL")).toHaveTextContent("https://nexus.example.com");
    expect(tile("Username")).toHaveTextContent("reader");
    expect(tile("Rate limit")).toHaveTextContent("2.0 MiB/s · 20 files/s");
    expect(tile("When a file already exists")).toHaveTextContent("Skip");
    expect(tile("Time window")).toHaveTextContent("→ -");
    const releases = screen.getByText("maven-releases").closest("tr")!;
    expect(within(releases).getByText("Import")).toBeInTheDocument();
    expect(within(releases).getByText("Not finished")).toBeInTheDocument();
    expect(within(releases).getByText("120")).toBeInTheDocument();
    const central = screen.getByText("maven-central").closest("tr")!;
    expect(within(central).getByText("Configure")).toBeInTheDocument();
    expect(within(central).getByText("Done")).toBeInTheDocument();
    expect(within(central).getByText("proxy configured; cache not copied")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Resume" })).not.toBeInTheDocument();
  });

  it("lists the report with checksum results, filters by status and pages", async () => {
    db.migrationItems.push(
      ...Array.from({ length: 50 }, (_, i) => ({
        ...db.migrationItems[0]!,
        id: 100 + i,
        path: `bulk/file-${i}.jar`,
      })),
    );
    renderAt("/admin/migrations/2");
    const user = userEvent.setup();
    const broken = (await screen.findByText("com/company/lib/broken.jar")).closest("tr")!;
    expect(within(broken).getByText("Mismatch")).toBeInTheDocument();
    const imported = screen.getByText("com/company/lib/1.1/lib-1.1.jar").closest("tr")!;
    expect(within(imported).getByText("Match")).toBeInTheDocument();
    expect(within(imported).getByText(`sha256:${"a".repeat(64)}`)).toBeInTheDocument();
    expect(within(imported).getByText("releases → maven-releases")).toBeInTheDocument();
    const failed = screen.getByText("com/company/lib/1.3/lib-1.3.jar").closest("tr")!;
    expect(within(failed).getByText("download failed: HTTP 500")).toBeInTheDocument();
    expect(within(failed).getByText("Unavailable")).toBeInTheDocument();
    expect(within(failed).getByText(`sha1:${"b".repeat(40)}`)).toBeInTheDocument();
    expect(screen.queryByText("bulk/file-49.jar")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("bulk/file-49.jar")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();

    await user.selectOptions(screen.getByLabelText("Filter by status"), "failed");
    await waitFor(() => expect(screen.queryByText("com/company/lib/broken.jar")).not.toBeInTheDocument());
    expect(screen.getByText("com/company/lib/1.3/lib-1.3.jar")).toBeInTheDocument();
    expect(requestsTo("GET", "/api/v1/migrations/2/items?status=failed&limit=50")).not.toHaveLength(0);

    db.migrationItems = [];
    await user.selectOptions(screen.getByLabelText("Filter by status"), "skipped");
    expect(await screen.findByText("No files in the report")).toBeInTheDocument();
  });

  it("cancels a running job and resumes it", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
    renderAt("/admin/migrations/2");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Cancel job" }));
    expect(confirm).toHaveBeenCalledWith(
      "Cancel this migration? Progress is kept and the job can be resumed.",
    );
    expect(await screen.findByRole("button", { name: "Resume" })).toBeInTheDocument();
    expect(screen.getByText("Cancelled")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel job" })).not.toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/migrations/2/cancel")).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Resume" }));
    expect(await screen.findByRole("button", { name: "Cancel job" })).toBeInTheDocument();
    expect(screen.getByText("Queued")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/migrations/2/resume")).toHaveLength(1);
  });

  it("keeps a running job when cancelling is not confirmed and reports action errors", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    renderAt("/admin/migrations/2");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Cancel job" }));
    expect(confirm).toHaveBeenCalled();
    expect(requestsTo("POST", "/api/v1/migrations/2/cancel")).toHaveLength(0);
    db.migrations[0]!.status = "succeeded";
    confirm.mockReturnValue(true);
    await user.click(screen.getByRole("button", { name: "Cancel job" }));
    expect(await screen.findByText("job is not running")).toBeInTheDocument();
  });

  it("shows the error of a failed assessment and resumes it", async () => {
    renderAt("/admin/migrations/1");
    const user = userEvent.setup();
    expect(await screen.findByText("The job failed: nexus returned HTTP 503")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /#1/ })).toBeInTheDocument();
    expect(tile("Importable")).toHaveTextContent("9");
    expect(tile("Mode")).toHaveTextContent("Assess (dry run)");
    expect(tile("Rate limit")).toHaveTextContent("Unlimited · Unlimited");
    expect(tile("Time window")).toHaveTextContent("All files");
    expect(tile("Username")).toHaveTextContent("-");
    expect(screen.queryByText("Refreshing automatically while the job runs.")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Resume" }));
    expect(await screen.findByText("Queued")).toBeInTheDocument();
    expect(screen.queryByText("The job failed: nexus returned HTTP 503")).not.toBeInTheDocument();
  });

  it("refreshes while the job runs", async () => {
    renderAt("/admin/migrations/2");
    await screen.findByText("Running");
    Object.assign(db.migrations[0]!, {
      status: "succeeded",
      totals: { ...db.migrations[0]!.totals, imported: 113 },
    });
    expect(await screen.findByText("Succeeded", {}, { timeout: 8000 })).toBeInTheDocument();
    expect(tile("Imported")).toHaveTextContent("113");
    expect(screen.queryByRole("button", { name: "Cancel job" })).not.toBeInTheDocument();
  });

  it("reports a missing job and links back to the list", async () => {
    renderAt("/admin/migrations/999");
    expect(await screen.findByText(/^Not found\./)).toBeInTheDocument();
    const { router } = renderAt("/admin/migrations/2");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "All migrations" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/migrations"));
  });
});
