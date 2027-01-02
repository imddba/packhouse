import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

function requestsTo(method: string, path: string) {
  return db.requests.filter((r) => r.method === method && r.path === path);
}

describe("background jobs", () => {
  it("lists jobs with their status and last result", async () => {
    renderAt("/admin/jobs");
    const recycle = (await screen.findByText("Empty expired recycle bin")).closest("tr")!;
    expect(within(recycle).getByText("Succeeded")).toBeInTheDocument();
    expect(within(recycle).getByText("Every 1 hour")).toBeInTheDocument();
    expect(within(recycle).getByText("deleted: 12")).toBeInTheDocument();
    expect(within(recycle).getByText("1.5 s")).toBeInTheDocument();
    const exportRow = screen.getByText("Metadata export").closest("tr")!;
    expect(within(exportRow).getByText("Running")).toBeInTheDocument();
    expect(within(exportRow).getByText("Daily at 03:00 (server time zone)")).toBeInTheDocument();
    expect(within(exportRow).getByText("node-a")).toBeInTheDocument();
    expect(within(exportRow).getByText("storage unavailable")).toBeInTheDocument();
    expect(within(exportRow).getByRole("button", { name: "Run metadata_export now" })).toBeDisabled();
    const scan = screen.getByText("Orphaned object scan").closest("tr")!;
    expect(within(scan).getByText("Requested")).toBeInTheDocument();
    expect(within(scan).getByText("Weekly on Sunday at 03:00 (Asia/Shanghai)")).toBeInTheDocument();
    const reindex = screen.getByText("Rebuild index", { selector: "span" }).closest("tr")!;
    expect(within(reindex).getByText("Not run yet")).toBeInTheDocument();
    expect(within(reindex).getAllByText("On demand")).toHaveLength(2);
    expect(within(reindex).queryByRole("button")).not.toBeInTheDocument();
  });

  it("requests a run", async () => {
    renderAt("/admin/jobs");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run recycle now" }));
    await waitFor(() => expect(requestsTo("POST", "/api/v1/jobs/recycle/run")).toHaveLength(1));
  });

  it("starts a reindex and reports validation errors", async () => {
    renderAt("/admin/jobs");
    const user = userEvent.setup();
    const start = await screen.findByRole("button", { name: "Start rebuild" });
    expect(start).toBeDisabled();
    await user.click(await screen.findByLabelText("maven-releases"));
    await user.click(screen.getByLabelText(/Restore dist-tags/));
    await user.click(start);
    expect(await screen.findByText(/Rebuild requested/)).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/reindex")[0]?.body).toEqual({
      repositories: ["maven-releases"],
      restore_metadata: false,
    });
    await user.click(screen.getByLabelText("maven-releases"));
    await user.selectOptions(screen.getByLabelText(/every hosted and proxy repository of a format/), "go");
    await user.click(start);
    await waitFor(() => expect(requestsTo("POST", "/api/v1/reindex")).toHaveLength(2));
    expect(requestsTo("POST", "/api/v1/reindex")[1]?.body).toEqual({ format: "go", restore_metadata: false });
  });

  it("shows the orphan report and deletes orphans after confirmation", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
    renderAt("/admin/jobs");
    const user = userEvent.setup();
    expect(await screen.findByText("maven-releases/com/x/orphan.jar")).toBeInTheDocument();
    expect(screen.getByText("No such repository")).toBeInTheDocument();
    expect(screen.getByText(/Scanned 120 objects/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Delete orphans" }));
    expect(confirm).toHaveBeenCalledWith(
      "Delete 2 objects listed in the report? Each object is checked again first.",
    );
    expect(await screen.findByText(/Deleted 2 objects \(3.0 KiB\)/)).toBeInTheDocument();
    expect(await screen.findByText("The last scan found no orphaned objects")).toBeInTheDocument();
  });

  it("says when there is no orphan report", async () => {
    db.orphanReport = null;
    renderAt("/admin/jobs");
    expect(await screen.findByText("No orphan scan report yet")).toBeInTheDocument();
  });

  it("is reachable from the admin tabs", async () => {
    renderAt("/admin/repositories");
    const user = userEvent.setup();
    expect(await screen.findByText("3 packages, 12 files, 2.0 KiB")).toBeInTheDocument();
    await user.click(await screen.findByRole("link", { name: "Background jobs" }));
    expect(await screen.findByText("Empty expired recycle bin")).toBeInTheDocument();
  });
});
