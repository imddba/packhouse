import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, http, HttpResponse, server } from "@/test/server";

const jarPath = "com/company/demo/demo-lib/1.0.0/demo-lib-1.0.0.jar";

function purgeRequests() {
  return db.requests.filter((r) => r.path === "/api/internal/purge");
}

async function openPurge(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByLabelText("More actions for com.company.demo:demo-lib 1.0.0"));
  await user.click(screen.getByRole("menuitem", { name: "Purge now" }));
}

describe("immediate purge", () => {
  it("purges a version after the reason, package name and version are typed", async () => {
    renderAt("/components/11/versions/1.0.0");
    const user = userEvent.setup();
    await openPurge(user);
    const dialog = screen.getByRole("dialog", {
      name: "Purge com.company.demo:demo-lib version 1.0.0 immediately",
    });
    const submit = within(dialog).getByRole("button", { name: "Purge permanently" });
    expect(submit).toBeDisabled();
    await user.type(within(dialog).getByLabelText("Reason (recorded in the audit log)"), "malicious build");
    await user.type(within(dialog).getByLabelText("package name"), "com.company.demo:demo-lib");
    expect(submit).toBeDisabled();
    await user.type(within(dialog).getByLabelText("version"), "1.0.1");
    expect(submit).toBeDisabled();
    await user.clear(within(dialog).getByLabelText("version"));
    await user.type(within(dialog).getByLabelText("version"), "1.0.0");
    expect(within(dialog).queryByText(/never fetched from the upstream/)).not.toBeInTheDocument();
    await user.click(submit);
    expect(await screen.findByText("Purged 2 files.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    const [req] = purgeRequests();
    expect(req?.body).toEqual({
      repository: "maven-releases",
      target: "version",
      package: "com.company.demo:demo-lib",
      version: "1.0.0",
      reason: "malicious build",
    });
    expect(req?.headers.get("X-Pkg-Client")).toBe("portal");
  });

  it("purges a version from the version list", async () => {
    renderAt("/components/11");
    const user = userEvent.setup();
    await openPurge(user);
    expect(
      screen.getByRole("dialog", { name: "Purge com.company.demo:demo-lib version 1.0.0 immediately" }),
    ).toBeInTheDocument();
  });

  it("purges a single file from the version page and reports failures", async () => {
    renderAt("/components/11/versions/1.0.0");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Purge demo-lib-1.0.0.jar now" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Reason (recorded in the audit log)"), "secret");
    await user.type(within(dialog).getByLabelText("file path"), jarPath);
    server.use(
      http.post("*/api/internal/purge", () =>
        HttpResponse.json(
          { code: "unavailable", message: "storage delete failed", request_id: "r" },
          { status: 503 },
        ),
      ),
    );
    await user.click(within(dialog).getByRole("button", { name: "Purge permanently" }));
    expect(await within(dialog).findByRole("alert")).toBeInTheDocument();
    server.resetHandlers();
    await user.click(within(dialog).getByRole("button", { name: "Purge permanently" }));
    expect(await screen.findByText("Purged 1 file.")).toBeInTheDocument();
    expect(screen.getByText(new RegExp(jarPath))).toBeInTheDocument();
  });

  it("can be cancelled", async () => {
    renderAt("/components/11/versions/1.0.0");
    const user = userEvent.setup();
    await openPurge(user);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(purgeRequests()).toHaveLength(0);
  });

  it("is hidden from users who do not administer the repository", async () => {
    db.repositories[0]!.can_admin = false;
    renderAt("/components/11/versions/1.0.0");
    expect(await screen.findByRole("link", { name: "demo-lib-1.0.0.jar" })).toBeInTheDocument();
    await waitFor(() =>
      expect(db.requests.some((r) => r.path === "/api/v1/repositories/maven-releases")).toBe(true),
    );
    expect(screen.queryByLabelText(/More actions for/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Purge .* now/ })).not.toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Delete com.company.demo:demo-lib 1.0.0/ }),
    ).toBeInTheDocument();
  });

  it("purges a file from the browse page", async () => {
    renderAt("/repositories/maven-releases?path=com");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Purge demo.jar now" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Reason (recorded in the audit log)"), "pii");
    await user.type(within(dialog).getByLabelText("file path"), "com/demo.jar");
    await user.click(within(dialog).getByRole("button", { name: "Purge permanently" }));
    expect(await screen.findByText("Purged 1 file.")).toBeInTheDocument();
    expect(purgeRequests()[0]?.body).toEqual({
      repository: "maven-releases",
      target: "file",
      path: "com/demo.jar",
      reason: "pii",
    });
  });

  it("offers the deny rule for proxy repositories", async () => {
    server.use(
      http.get("*/api/v1/repositories/maven-central/browse", () =>
        HttpResponse.json({
          items: [
            { name: "org", path: "org", is_dir: true },
            { name: "evil.jar", path: "evil.jar", is_dir: false },
          ],
        }),
      ),
    );
    renderAt("/repositories/maven-central");
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: "org/" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /Purge .* now/ })).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Purge evil.jar now" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Reason (recorded in the audit log)"), "malware");
    await user.type(within(dialog).getByLabelText("file path"), "evil.jar");
    await user.click(
      within(dialog).getByLabelText("Also deny this path so it is never fetched from the upstream again"),
    );
    await user.click(within(dialog).getByRole("button", { name: "Purge permanently" }));
    expect(await screen.findByText("Purged 1 file and denied the path.")).toBeInTheDocument();
    expect(purgeRequests()[0]?.body).toMatchObject({ repository: "maven-central", deny: true });
  });

  it("has no purge action in group repositories", async () => {
    renderAt("/repositories/maven-public");
    expect(await screen.findByText(/<mirrorOf>/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Purge/ })).not.toBeInTheDocument();
  });
});
