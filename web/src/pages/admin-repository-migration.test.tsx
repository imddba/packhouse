import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, err, http, server } from "@/test/server";

function migrationRequests(name: string) {
  return db.requests.filter((r) => r.method === "PUT" && r.path === `/api/v1/repositories/${name}/migration`);
}

describe("repository migration settings", () => {
  it("shows the migration state in the repository list", async () => {
    db.repositories[1]!.migration_state = "passthrough";
    db.repositories[4]!.migration_state = "dual_read";
    renderAt("/admin/repositories");
    const snapshots = (await screen.findByText("maven-snapshots")).closest("tr")!;
    expect(within(snapshots).getByText("Passthrough")).toBeInTheDocument();
    const go = screen.getByText("go-hosted").closest("tr")!;
    expect(within(go).getByText("Dual read")).toBeInTheDocument();
    const releases = screen.getByText("maven-releases").closest("tr")!;
    expect(within(releases).getByText("Local")).toBeInTheDocument();
  });

  it("switches a hosted repository to passthrough", async () => {
    const { router } = renderAt("/admin/repositories/maven-releases/edit");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "Nexus migration" }));
    const state = await screen.findByLabelText("Migration state");
    expect(state).toHaveValue("local");
    expect(
      screen.getByText("Only Packhouse content is served; Nexus is no longer used."),
    ).toBeInTheDocument();
    expect(screen.getByText("Leave empty for anonymous access.")).toBeInTheDocument();
    expect(screen.getByLabelText("Nexus repository")).toHaveAttribute("placeholder", "maven-releases");
    await user.selectOptions(state, "passthrough");
    expect(screen.getByText("All requests are forwarded to Nexus.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save migration settings" }));
    expect(
      await screen.findByText("A Nexus URL is required for passthrough and dual read."),
    ).toBeInTheDocument();
    expect(migrationRequests("maven-releases")).toHaveLength(0);

    await user.type(screen.getByLabelText("Nexus URL"), "https://nexus.example.com");
    await user.type(screen.getByLabelText("Nexus repository"), "releases");
    await user.type(screen.getByLabelText("Nexus username"), "reader");
    await user.type(screen.getByLabelText("Nexus password"), "nexus-secret");
    await user.click(screen.getByRole("button", { name: "Save migration settings" }));
    expect(await screen.findByText("Migration settings saved.")).toBeInTheDocument();
    expect(migrationRequests("maven-releases")[0]?.body).toEqual({
      state: "passthrough",
      nexus: {
        url: "https://nexus.example.com",
        repository: "releases",
        username: "reader",
        password: "nexus-secret",
      },
    });
    expect(screen.getByLabelText("Nexus password")).toHaveValue("");
    expect(await screen.findByText("A password is stored; leave empty to keep it.")).toBeInTheDocument();
    expect(await screen.findByText("Passthrough", { selector: "span" })).toBeInTheDocument();
    expect(db.repositories[0]?.migration_state).toBe("passthrough");
    expect(router.state.location.pathname).toBe("/admin/repositories/maven-releases/edit");

    await user.selectOptions(screen.getByLabelText("Migration state"), "dual_read");
    expect(screen.getByText("Packhouse first, Nexus on a miss; writes go to Packhouse.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save migration settings" }));
    await waitFor(() => expect(migrationRequests("maven-releases")).toHaveLength(2));
    expect(migrationRequests("maven-releases")[1]?.body).toEqual({
      state: "dual_read",
      nexus: { url: "https://nexus.example.com", repository: "releases", username: "reader" },
    });
  });

  it("offers dual read only for hosted repositories and switches a proxy back to local", async () => {
    db.repositories[2] = {
      ...db.repositories[2]!,
      migration_state: "passthrough",
      nexus: { url: "https://nexus.example.com", has_password: false },
    };
    renderAt("/admin/repositories/maven-central/edit");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "Nexus migration" }));
    const state = await screen.findByLabelText("Migration state");
    expect(state).toHaveValue("passthrough");
    expect(screen.getByRole("option", { name: "Dual read" })).toBeDisabled();
    expect(screen.getByText("Dual read is only available for hosted repositories.")).toBeInTheDocument();
    expect(screen.getByLabelText("Nexus URL")).toHaveValue("https://nexus.example.com");
    await user.selectOptions(state, "local");
    await user.clear(screen.getByLabelText("Nexus URL"));
    await user.click(screen.getByRole("button", { name: "Save migration settings" }));
    await waitFor(() => expect(migrationRequests("maven-central")).toHaveLength(1));
    expect(migrationRequests("maven-central")[0]?.body).toEqual({ state: "local" });
  });

  it("keeps settings and migration edits apart and warns about unsaved ones", async () => {
    const { router } = renderAt("/admin/repositories/maven-releases/edit");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "Nexus migration" }));
    await user.type(screen.getByLabelText("Nexus URL"), "https://nexus.example.com");
    expect(screen.getByRole("tab", { name: /Nexus migration.*Unsaved changes/ })).toBeInTheDocument();
    await user.click(screen.getByRole("tab", { name: "Repository settings" }));
    await user.click(screen.getByLabelText("Check upstream for the same package name before publishing"));
    expect(screen.getByRole("tab", { name: /Repository settings.*Unsaved changes/ })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save repository settings" }));
    expect(await screen.findByText(/Repository settings saved/)).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/admin/repositories/maven-releases/edit");
    expect(screen.getByRole("tab", { name: /Nexus migration/ })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByLabelText("Nexus URL")).toHaveValue("https://nexus.example.com");
    expect(migrationRequests("maven-releases")).toHaveLength(0);
  });

  it("reports server errors", async () => {
    server.use(
      http.put("*/api/v1/repositories/:name/migration", () =>
        err(400, "invalid_argument", "nexus url must be absolute"),
      ),
    );
    renderAt("/admin/repositories/go-hosted/edit");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "Nexus migration" }));
    await user.selectOptions(await screen.findByLabelText("Migration state"), "passthrough");
    await user.type(screen.getByLabelText("Nexus URL"), "nexus");
    await user.click(screen.getByRole("button", { name: "Save migration settings" }));
    expect(await screen.findByText("nexus url must be absolute")).toBeInTheDocument();
    expect(screen.queryByText("Migration settings saved.")).not.toBeInTheDocument();
  });
});
