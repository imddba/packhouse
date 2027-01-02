import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

describe("admin groups", () => {
  it("lists groups with members, grants and namespaces and manages local members", async () => {
    db.users.push({
      id: 7,
      username: "carol",
      source: "local",
      status: "active",
      groups: [],
      must_change_password: false,
      created_at: "2026-12-31T10:00:00Z",
    });
    const { router } = renderAt("/admin/users");
    const user = userEvent.setup();
    const row = (await screen.findByRole("button", { name: "team-b" })).closest("tr")!;
    expect(within(row).getByText("1")).toBeInTheDocument();
    expect(screen.getByText("Administrators")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "team-a" }));
    expect(router.state.location.search).toBe("?group=team-a");
    expect(await screen.findByText("git.example.com/team-a/")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Manage grants" })).toHaveAttribute("href", "/admin/grants");
    const members = screen.getByRole("heading", { name: "Members" }).closest("section")!;
    expect(within(members).getByText("alice")).toBeInTheDocument();

    await user.type(screen.getByLabelText("Add a local account"), "nobody");
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("No account named nobody")).toBeInTheDocument();

    await user.clear(screen.getByLabelText("Add a local account"));
    await user.type(screen.getByLabelText("Add a local account"), "carol");
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await within(members).findByText("carol")).toBeInTheDocument();
    expect(db.requests.some((r) => r.method === "PUT" && r.path === "/api/v1/groups/team-a/members/7")).toBe(
      true,
    );

    await user.click(screen.getByRole("button", { name: "Remove carol from the group" }));
    await waitFor(() => expect(within(members).queryByText("carol")).not.toBeInTheDocument());
    expect(db.users.find((u) => u.id === 7)?.groups).toEqual([]);

    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(router.state.location.search).toBe("");
  });

  it("does not offer to remove single sign-on members", async () => {
    renderAt("/admin/users?group=team-b");
    expect(await screen.findByText("The group owns no namespaces")).toBeInTheDocument();
    const members = screen.getByRole("heading", { name: "Members" }).closest("section")!;
    expect(within(members).getByText("sso-bob")).toBeInTheDocument();
    expect(within(members).queryByRole("button", { name: /Remove/ })).not.toBeInTheDocument();
  });
});
