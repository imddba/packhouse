import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

function requestsTo(method: string, path: string) {
  return db.requests.filter((r) => r.method === method && r.path === path);
}

async function connect(user: ReturnType<typeof userEvent.setup>, password = "nexus-secret") {
  await user.type(await screen.findByLabelText("Nexus URL"), "https://nexus.example.com");
  await user.type(screen.getByLabelText("Username"), "reader");
  await user.type(screen.getByLabelText("Password"), password);
  await user.click(screen.getByRole("button", { name: "Test connection" }));
}

describe("migration jobs", () => {
  it("lists jobs and is reachable from the admin navigation", async () => {
    const { router } = renderAt("/admin/users");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Migration" }));
    const row = (await screen.findByRole("link", { name: "nightly" })).closest("tr")!;
    expect(within(row).getByText("Running")).toBeInTheDocument();
    expect(within(row).getByText("Import")).toBeInTheDocument();
    expect(within(row).getByText("80 / 120 files, 2 failed")).toBeInTheDocument();
    expect(within(row).getByText("https://nexus.example.com")).toBeInTheDocument();
    const old = screen.getByRole("link", { name: "#1" }).closest("tr")!;
    expect(within(old).getByText("Failed")).toBeInTheDocument();
    expect(within(old).getByText("Assess (dry run)")).toBeInTheDocument();
    await user.click(within(row).getByRole("link", { name: "nightly" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/migrations/2"));
  });

  it("pages through older jobs", async () => {
    const base = db.migrations[1]!;
    db.migrations = Array.from({ length: 51 }, (_, i) => ({ ...base, id: 100 + i, name: `job-${i}` }));
    renderAt("/admin/migrations");
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: "job-0" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "job-50" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: "job-50" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });

  it("shows an empty list", async () => {
    db.migrations = [];
    renderAt("/admin/migrations");
    expect(await screen.findByText("No migration jobs yet")).toBeInTheDocument();
  });

  it("requires the Nexus URL and reports connection failures", async () => {
    renderAt("/admin/migrations");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "New migration" }));
    await user.click(await screen.findByRole("button", { name: "Test connection" }));
    expect(await screen.findByText("Required")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/migrations/connect")).toHaveLength(0);
    await connect(user, "wrong");
    expect(await screen.findByText("nexus rejected the credentials")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/migrations/connect")[0]?.body).toEqual({
      url: "https://nexus.example.com",
      username: "reader",
      password: "wrong",
    });
    expect(screen.queryByRole("button", { name: "Start migration" })).not.toBeInTheDocument();
  });

  it("connects, selects repositories and creates a job", async () => {
    const { router } = renderAt("/admin/migrations/new");
    const user = userEvent.setup();
    await connect(user);
    expect(await screen.findByText("Connected; repositories found: 4.")).toBeInTheDocument();
    expect(screen.getByLabelText("Select pypi-hosted")).toBeDisabled();
    expect(screen.getByText("Format not supported")).toBeInTheDocument();
    expect(screen.queryByLabelText("Target repository for pypi-hosted")).not.toBeInTheDocument();
    expect(screen.getByText("Remote: https://repo1.maven.org/maven2/")).toBeInTheDocument();
    expect(screen.getByText("Members: releases, central")).toBeInTheDocument();
    expect(screen.getByText("Already exists in Packhouse (proxy)")).toBeInTheDocument();
    expect(screen.getByText("Import files")).toBeInTheDocument();
    expect(screen.getByText("Configure proxy (no cache copied)")).toBeInTheDocument();
    expect(screen.getByText("Create group with the same members")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Start migration" }));
    expect(await screen.findByText("Select at least one repository.")).toBeInTheDocument();
    expect(requestsTo("POST", "/api/v1/migrations")).toHaveLength(0);

    await user.click(screen.getByLabelText("Select releases"));
    const target = screen.getByLabelText("Target repository for releases");
    await user.clear(target);
    await user.type(target, "team-releases");
    await user.click(screen.getByLabelText("Select public"));
    await user.type(screen.getByLabelText("Job name"), "first wave");
    await user.selectOptions(screen.getByLabelText("Mode"), "assess");
    await user.selectOptions(screen.getByLabelText("When a file already exists"), "overwrite");
    await user.type(screen.getByLabelText("Bandwidth limit (MiB/s)"), "1.5");
    await user.type(screen.getByLabelText("Files per second"), "10");
    fireEvent.change(screen.getByLabelText("Modified since"), { target: { value: "2026-12-01T08:30" } });
    await user.click(screen.getByRole("button", { name: "Start migration" }));

    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/migrations/12"));
    expect(requestsTo("POST", "/api/v1/migrations")[0]?.body).toEqual({
      name: "first wave",
      connection: { url: "https://nexus.example.com", username: "reader", password: "nexus-secret" },
      mode: "assess",
      conflict: "overwrite",
      rate_limit_bytes_per_second: 1572864,
      rate_limit_files_per_second: 10,
      since: new Date("2026-12-01T08:30").toISOString(),
      repositories: [
        { source: "releases", target: "team-releases", create: true },
        { source: "public", target: "public", create: true },
      ],
    });
    expect(await screen.findByText("first wave")).toBeInTheDocument();
    expect(screen.getByText("Queued")).toBeInTheDocument();
  });

  it("selects all supported repositories with defaults", async () => {
    const { router } = renderAt("/admin/migrations/new");
    const user = userEvent.setup();
    await connect(user);
    const all = await screen.findByLabelText("Select all supported repositories");
    await user.click(all);
    expect(screen.getByLabelText("Select releases")).toBeChecked();
    expect(screen.getByLabelText("Select central")).toBeChecked();
    expect(screen.getByLabelText("Select pypi-hosted")).not.toBeChecked();
    expect(all).toBeChecked();
    await user.click(screen.getByLabelText("Select central"));
    expect(all).not.toBeChecked();
    await user.click(all);
    await user.click(all);
    expect(screen.getByLabelText("Select releases")).not.toBeChecked();
    await user.click(all);
    await user.click(screen.getByRole("button", { name: "Start migration" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/migrations/12"));
    expect(requestsTo("POST", "/api/v1/migrations")[0]?.body).toEqual({
      connection: { url: "https://nexus.example.com", username: "reader", password: "nexus-secret" },
      mode: "import",
      conflict: "skip",
      repositories: [
        { source: "releases", target: "releases", create: true },
        { source: "central", target: "central", create: true },
        { source: "public", target: "public", create: true },
      ],
    });
  });

  it("handles a Nexus without repositories and leaves the form", async () => {
    db.nexus = [];
    const { router } = renderAt("/admin/migrations/new");
    const user = userEvent.setup();
    await connect(user);
    expect(await screen.findByText("Nexus has no repositories")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/migrations"));
  });
});
