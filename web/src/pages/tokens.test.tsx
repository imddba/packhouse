import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { adminSession, db } from "@/test/server";

describe("tokens", () => {
  it("creates a group token restricted to a repository and shows the secret once", async () => {
    renderAt("/tokens");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "deploy");
    await user.click(screen.getByLabelText("Write"));
    await user.selectOptions(screen.getByLabelText("Expires in"), "30");
    await user.selectOptions(screen.getByLabelText("Owner"), "team-a");
    await user.click(await screen.findByLabelText("maven-releases"));
    await user.click(screen.getByRole("button", { name: "Create token" }));
    expect(await screen.findByText("pkg_secretvalue")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go" })).toHaveAttribute("href", "/guide/go#install");
    expect(screen.getByText(/a \.netrc entry/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Maven" })).toHaveAttribute("href", "/guide/maven#install");
    const req = db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/tokens");
    expect(req?.body).toEqual({
      name: "deploy",
      scopes: ["read", "write"],
      repositories: ["maven-releases"],
      expires_in_days: 30,
      owner_group: "team-a",
    });
  });

  it("limits personal token lifetimes of SSO users", async () => {
    db.session = { ...adminSession, source: "oidc", personal_token_max_days: 30 };
    renderAt("/tokens");
    const user = userEvent.setup();
    const expires = await screen.findByLabelText("Expires in");
    expect(
      within(expires)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["30 days"]);
    expect(expires).toHaveValue("30");
    await user.selectOptions(screen.getByLabelText("Owner"), "team-a");
    expect(within(expires).getAllByRole("option")).toHaveLength(4);
    await user.selectOptions(expires, "365");
    await user.selectOptions(screen.getByLabelText("Owner"), "");
    await waitFor(() => expect(expires).toHaveValue("30"));
  });

  it("requires a name and a scope", async () => {
    renderAt("/tokens");
    const user = userEvent.setup();
    await user.click(await screen.findByLabelText("Read"));
    await user.click(screen.getByRole("button", { name: "Create token" }));
    expect(await screen.findByText("Required")).toBeInTheDocument();
    expect(screen.getByText("Choose at least one scope")).toBeInTheDocument();
  });

  it("revokes a token after confirmation", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    renderAt("/tokens");
    const row = (await screen.findByText("ci")).closest("tr") as HTMLElement;
    expect(within(row).getByText("All")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(within(row).getByRole("button", { name: "Revoke" }));
    expect(await screen.findByText("No tokens yet")).toBeInTheDocument();
  });
});
