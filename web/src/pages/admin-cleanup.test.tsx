import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, http, HttpResponse, server } from "@/test/server";

function requestsTo(method: string, path: string) {
  return db.requests.filter((r) => r.method === method && r.path === path);
}

describe("cleanup policies", () => {
  it("opens from the repository list and shows the policies", async () => {
    renderAt("/admin/repositories");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Cleanup policies of maven-releases" }));
    expect(await screen.findByText("Cleanup policies: maven-releases")).toBeInTheDocument();
    const row = (await screen.findByText("keep five")).closest("tr")!;
    expect(within(row).getByText("Beyond the newest 5 versions")).toBeInTheDocument();
    expect(within(row).getByText("Except 1.*")).toBeInTheDocument();
    expect(within(row).getByText("Disabled")).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Enable" })).toBeDisabled();
    const other = screen.getByText("old snapshots").closest("tr")!;
    expect(within(other).getByText("Snapshots")).toBeInTheDocument();
    expect(within(other).getByText("Older than 30 days")).toBeInTheDocument();
    expect(within(other).getByText("Keep at least 2 versions")).toBeInTheDocument();
    expect(within(other).getByText(/3 files, 2.0 KiB/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Cleanup policies of maven-public" })).not.toBeInTheDocument();
  });

  it("creates a hosted policy", async () => {
    renderAt("/admin/repositories/maven-releases/cleanup");
    const user = userEvent.setup();
    await screen.findByText("keep five");
    await user.type(screen.getByLabelText("Name"), "prune");
    await user.type(screen.getByLabelText("Older than (days)"), "90");
    await user.type(screen.getByLabelText("Keep the newest N versions"), "3");
    await user.selectOptions(screen.getByLabelText("Release type"), "prerelease");
    await user.type(screen.getByLabelText("Always keep (versions)"), "1");
    await user.type(screen.getByLabelText("Excluded versions"), "1.*{enter}{enter}*-lts");
    await user.click(screen.getByRole("button", { name: "Create policy" }));
    expect(await screen.findByText("prune")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/repositories/maven-releases/cleanup-policies")[0]?.body).toEqual({
      name: "prune",
      rules: {
        older_than_days: 90,
        keep_latest: 3,
        release_type: "prerelease",
        min_keep: 1,
        exclude_versions: ["1.*", "*-lts"],
      },
    });
  });

  it("shows server validation errors", async () => {
    renderAt("/admin/repositories/maven-releases/cleanup");
    const user = userEvent.setup();
    await screen.findByText("keep five");
    await user.type(screen.getByLabelText("Name"), "nothing");
    await user.click(screen.getByRole("button", { name: "Create policy" }));
    expect(await screen.findByText(/needs at least one rule/)).toBeInTheDocument();
  });

  it("previews, then enables a policy", async () => {
    renderAt("/admin/repositories/maven-releases/cleanup");
    const user = userEvent.setup();
    const row = (await screen.findByText("keep five")).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Preview" }));
    expect(await screen.findByText("Preview: keep five")).toBeInTheDocument();
    expect(screen.getByText("3 items would be deleted (4.0 KiB). Showing the first 2.")).toBeInTheDocument();
    expect(screen.getByText("com.company:lib 2.1.0")).toBeInTheDocument();
    expect(screen.getByText("Never")).toBeInTheDocument();
    const enable = await within(row).findByRole("button", { name: "Enable" });
    await waitFor(() => expect(enable).toBeEnabled());
    await user.click(enable);
    expect(await within(row).findByText("Enabled")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/cleanup-policies/1/enable")).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByText("Preview: keep five")).not.toBeInTheDocument();
  });

  it("shows the background preview while it waits and runs", async () => {
    const states = [
      { status: "queued", found: 0, found_bytes: 0 },
      { status: "running", found: 7, found_bytes: 2048 },
    ];
    server.use(
      http.get("*/api/v1/cleanup-policies/:id/preview-run", () => {
        const next = states.shift();
        if (!next) return undefined;
        return HttpResponse.json({
          ...next,
          current: false,
          requested_by: "admin",
          requested_at: "2026-12-31T10:00:00Z",
        });
      }),
    );
    renderAt("/admin/repositories/maven-releases/cleanup");
    const user = userEvent.setup();
    const row = (await screen.findByText("keep five")).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Preview" }));
    expect(await screen.findByText(/Waiting for the cleanup_preview background job/)).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/cleanup-policies/1/preview-run")).toHaveLength(1);
    expect(
      await screen.findByText(
        "Scanning the repository: 7 items found so far (2.0 KiB).",
        {},
        { timeout: 6000 },
      ),
    ).toBeInTheDocument();
    expect(await screen.findByText("com.company:lib 2.1.0", {}, { timeout: 6000 })).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Enable" })).toBeInTheDocument();
  });

  it("reports failed and outdated previews", async () => {
    server.use(
      http.get("*/api/v1/cleanup-policies/:id/preview-run", ({ params }) =>
        HttpResponse.json(
          Number(params.id) === 1
            ? {
                status: "failed",
                error: "storage unavailable",
                current: false,
                requested_by: "admin",
                requested_at: "2026-12-31T10:00:00Z",
                found: 0,
                found_bytes: 0,
              }
            : {
                status: "succeeded",
                current: false,
                requested_by: "admin",
                requested_at: "2026-12-31T10:00:00Z",
                found: 0,
                found_bytes: 0,
                result: { items: [], total: 0, total_bytes: 0, truncated: false },
              },
        ),
      ),
    );
    renderAt("/admin/repositories/maven-releases/cleanup");
    const user = userEvent.setup();
    const first = (await screen.findByText("keep five")).closest("tr")!;
    await user.click(within(first).getByRole("button", { name: "Preview" }));
    expect(await screen.findByText("The preview failed: storage unavailable")).toBeInTheDocument();
    const second = screen.getByText("old snapshots").closest("tr")!;
    await user.click(within(second).getByRole("button", { name: "Preview" }));
    expect(await screen.findByText(/The rules changed after this preview/)).toBeInTheDocument();
    expect(screen.getByText("Nothing matches this policy now")).toBeInTheDocument();
  });

  it("disables, edits and deletes policies", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
    renderAt("/admin/repositories/maven-releases/cleanup");
    const user = userEvent.setup();
    const other = (await screen.findByText("old snapshots")).closest("tr")!;
    await user.click(within(other).getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(requestsTo("POST", "/api/v1/cleanup-policies/2/disable")).toHaveLength(1));

    await user.click(screen.getByRole("button", { name: "Edit policy keep five" }));
    expect(await screen.findByRole("button", { name: "Save policy" })).toBeInTheDocument();
    const name = screen.getByLabelText("Name");
    await waitFor(() => expect(name).toHaveValue("keep five"));
    await user.clear(name);
    await user.type(name, "keep ten");
    await user.clear(screen.getByLabelText("Keep the newest N versions"));
    await user.type(screen.getByLabelText("Keep the newest N versions"), "10");
    await user.click(screen.getByRole("button", { name: "Save policy" }));
    expect(await screen.findByText("keep ten")).toBeInTheDocument();
    expect(requestsTo("PUT", "/api/v1/cleanup-policies/1")[0]?.body).toEqual({
      name: "keep ten",
      rules: { keep_latest: 10, exclude_versions: ["1.*"] },
    });

    const row = screen.getByText("keep ten").closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Delete" }));
    expect(confirm).toHaveBeenCalledWith("Delete the cleanup policy keep ten?");
    await waitFor(() => expect(screen.queryByText("keep ten")).not.toBeInTheDocument());
  });

  it("cancels editing", async () => {
    renderAt("/admin/repositories/maven-releases/cleanup");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Edit policy keep five" }));
    await user.click(await screen.findByRole("button", { name: "Cancel" }));
    expect(await screen.findByText("New policy")).toBeInTheDocument();
  });

  it("uses proxy rules and shows the default policy", async () => {
    renderAt("/admin/repositories/maven-central/cleanup");
    const user = userEvent.setup();
    expect(await screen.findByText(/the default policy for proxy repositories applies/)).toBeInTheDocument();
    expect(screen.getByText("Not downloaded for 180 days")).toBeInTheDocument();
    expect(screen.getByText("No cleanup policies for this repository")).toBeInTheDocument();
    expect(screen.queryByLabelText("Keep the newest N versions")).not.toBeInTheDocument();
    await user.type(screen.getByLabelText("Name"), "quota");
    await user.type(screen.getByLabelText("Cache quota (MiB)"), "512");
    await user.click(screen.getByRole("button", { name: "Create policy" }));
    const row = (await screen.findByText("quota")).closest("tr")!;
    expect(within(row).getByText("Quota 512 MiB")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/repositories/maven-central/cleanup-policies")[0]?.body).toEqual({
      name: "quota",
      rules: { max_cache_bytes: 512 * 1024 * 1024 },
    });
    await user.click(within(row).getByRole("button", { name: "Preview" }));
    expect(await screen.findByText("org/ext/a/1.0/a-1.0.jar")).toBeInTheDocument();
    expect(screen.getByText(/Enable the policy to run it/)).toBeInTheDocument();
  });

  it("explains that group repositories have no policies", async () => {
    renderAt("/admin/repositories/maven-public/cleanup");
    expect(await screen.findByText(/Group repositories have no cleanup policies/)).toBeInTheDocument();
  });
});
