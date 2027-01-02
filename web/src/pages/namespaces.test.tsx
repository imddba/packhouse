import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { adminSession, db, err, http, HttpResponse, server } from "@/test/server";

const alice = { ...adminSession, user_id: 2, username: "alice", groups: ["team-a"], admin: false };

function row(prefix: string) {
  return screen.getByText(prefix).closest("tr") as HTMLElement;
}

describe("namespaces", () => {
  it("lists registrations for members without admin actions and filters by status", async () => {
    db.session = alice;
    renderAt("/repositories");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Namespaces" }));
    expect(await screen.findByText("com.company")).toBeInTheDocument();
    const pending = row("git.example.com/team-a/");
    expect(within(pending).getByText("Pending")).toBeInTheDocument();
    expect(within(pending).getByText("alice")).toBeInTheDocument();
    expect(within(pending).getByText("-")).toBeInTheDocument();
    expect(within(row("com.company")).getByText("Approved")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Status"), "pending");
    await waitFor(() => expect(screen.queryByText("com.company")).not.toBeInTheDocument());
    expect(db.requests.some((r) => r.path === "/api/v1/namespaces?status=pending")).toBe(true);
    await user.selectOptions(screen.getByLabelText("Status"), "approved");
    expect(await screen.findByText("com.company")).toBeInTheDocument();
    expect(screen.queryByText("git.example.com/team-a/")).not.toBeInTheDocument();
    expect(db.requests.some((r) => r.path === "/api/v1/groups")).toBe(false);
  });

  it("submits a pending request from a group member", async () => {
    db.session = alice;
    renderAt("/namespaces");
    const user = userEvent.setup();
    const prefix = await screen.findByLabelText("Prefix");
    expect(prefix).toHaveAttribute("placeholder", "com.company.team");
    await user.click(screen.getByRole("button", { name: "Submit request" }));
    expect(await screen.findAllByText("Required")).toHaveLength(2);
    await user.selectOptions(screen.getByLabelText("Format"), "go");
    expect(prefix).toHaveAttribute("placeholder", "git.example.com/team/");
    expect(screen.getByText("Module path prefix, e.g. git.example.com/")).toBeInTheDocument();
    await user.type(prefix, "git.example.com/team-a/tools/");
    expect(
      screen.getByText("Overlaps the pending request git.example.com/team-a/ of group team-a."),
    ).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Owner group"), "team-a");
    await user.click(screen.getByRole("button", { name: "Submit request" }));
    expect(
      await screen.findByText(
        "Request for git.example.com/team-a/tools/ submitted; it takes effect after an administrator approves it.",
      ),
    ).toBeInTheDocument();
    const req = db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/namespaces");
    expect(req?.body).toEqual({
      format: "go",
      prefix: "git.example.com/team-a/tools/",
      owner_group: "team-a",
    });
    await screen.findByText("git.example.com/team-a/tools/");
    expect(within(row("git.example.com/team-a/tools/")).getByText("Pending")).toBeInTheDocument();
    expect(screen.getByLabelText("Prefix")).toHaveValue("");
  });

  it("shows conflicts returned by the server", async () => {
    db.session = alice;
    renderAt("/namespaces");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Prefix"), "com.company");
    expect(
      await screen.findByText("com.company is already registered to group pkg-admins.", { exact: false }),
    ).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Owner group"), "team-a");
    await user.click(screen.getByRole("button", { name: "Submit request" }));
    await waitFor(() =>
      expect(
        screen
          .getAllByRole("alert")
          .map((a) => a.textContent)
          .join(" "),
      ).toContain("namespace overlaps an existing registration"),
    );
  });

  it("warns about overlapping prefixes as you type, per format rules", async () => {
    db.session = alice;
    renderAt("/namespaces");
    const user = userEvent.setup();
    const prefix = await screen.findByLabelText("Prefix");
    await screen.findByText("com.company");
    await user.type(prefix, "com.compan");
    expect(screen.queryByText(/Overlaps/)).not.toBeInTheDocument();
    await user.type(prefix, "y.tools");
    expect(
      screen.getByText(
        "Overlaps com.company of group pkg-admins. Packages belong to the longest matching prefix, so check with that group first.",
      ),
    ).toBeInTheDocument();
    await user.clear(prefix);
    await user.type(prefix, "com");
    expect(screen.getByText(/^Overlaps com\.company/)).toBeInTheDocument();
    await user.clear(prefix);
    await user.type(prefix, "org.other");
    expect(screen.queryByText(/Overlaps/)).not.toBeInTheDocument();
  });

  it("tells users without a group how to get one", async () => {
    db.session = { ...alice, groups: [] };
    renderAt("/namespaces");
    expect(
      await screen.findByText(
        "You must belong to a group to request a namespace. Ask an administrator to add you to one.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Prefix")).not.toBeInTheDocument();
  });

  it("lets administrators register for any group immediately", async () => {
    server.use(
      http.get("*/api/v1/groups", () => HttpResponse.json({ items: ["pkg-admins", "team-a", "team-b"] })),
    );
    renderAt("/namespaces");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Prefix"), "com.teamb");
    await user.selectOptions(await screen.findByRole("combobox", { name: "Owner group" }), "team-b");
    await user.click(screen.getByRole("button", { name: "Submit request" }));
    expect(await screen.findByText("Namespace com.teamb registered.")).toBeInTheDocument();
    await screen.findByText("com.teamb");
    expect(within(row("com.teamb")).getByText("Approved")).toBeInTheDocument();
  });

  it("falls back to session groups when the group list fails", async () => {
    server.use(http.get("*/api/v1/groups", () => err(500, "internal", "boom")));
    renderAt("/namespaces");
    const select = await screen.findByLabelText("Owner group");
    expect(
      within(select)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Choose a group", "pkg-admins", "team-a"]);
  });

  it("approves, rejects and deletes as an administrator", async () => {
    const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValue(true);
    db.namespaces.push({
      id: 3,
      format: "maven",
      prefix: "com.other",
      owner_group: "team-a",
      status: "pending",
      requested_by: "alice",
      created_at: "2026-12-31T10:00:00Z",
      updated_at: "2026-12-31T10:00:00Z",
    });
    renderAt("/namespaces");
    const user = userEvent.setup();
    await screen.findByText("com.other");
    expect(within(row("com.company")).queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();

    await user.click(within(row("git.example.com/team-a/")).getByRole("button", { name: "Approve" }));
    await waitFor(() =>
      expect(within(row("git.example.com/team-a/")).getByText("Approved")).toBeInTheDocument(),
    );
    expect(within(row("git.example.com/team-a/")).getByText("admin")).toBeInTheDocument();

    await user.click(within(row("com.other")).getByRole("button", { name: "Reject" }));
    expect(screen.getByText("com.other")).toBeInTheDocument();
    await user.click(within(row("com.other")).getByRole("button", { name: "Reject" }));
    await waitFor(() => expect(screen.queryByText("com.other")).not.toBeInTheDocument());

    await user.click(within(row("com.company")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByText("com.company")).not.toBeInTheDocument());
    expect(confirm).toHaveBeenCalledTimes(3);
    expect(db.requests.filter((r) => r.method !== "GET").map((r) => `${r.method} ${r.path}`)).toEqual([
      "POST /api/v1/namespaces/2/approve",
      "POST /api/v1/namespaces/3/reject",
      "DELETE /api/v1/namespaces/1",
    ]);
  });

  it("shows action errors and empty lists", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    server.use(http.delete("*/api/v1/namespaces/:id", () => err(403, "forbidden", "nope")));
    renderAt("/namespaces");
    const user = userEvent.setup();
    await screen.findByText("com.company");
    await user.click(within(row("com.company")).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText(/^You do not have permission to do this/)).toBeInTheDocument();
    db.namespaces = [];
    await user.selectOptions(screen.getByLabelText("Status"), "pending");
    expect(await screen.findByText("No namespaces yet")).toBeInTheDocument();
  });

  it("reports list failures", async () => {
    server.use(http.get("*/api/v1/namespaces", () => err(500, "internal", "boom")));
    renderAt("/namespaces");
    expect(await screen.findByText(/^Internal server error/)).toBeInTheDocument();
  });
});
