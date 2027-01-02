import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, err, http, server } from "@/test/server";

describe("home", () => {
  it("searches from the overview", async () => {
    const { router } = renderAt("/");
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Search term" }), " demo ");
    await user.click(screen.getByRole("button", { name: "Search" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/search"));
    expect(router.state.location.search).toBe("?q=demo");
  });

  it("shows getting-started cards with the recommended group URL", async () => {
    renderAt("/");
    const start = await screen.findByRole("region", { name: "Getting started" });
    expect(await within(start).findByText("Recommended for installing: go-group")).toBeInTheDocument();
    expect(within(start).getByText("http://localhost:8080/repository/go-group/")).toBeInTheDocument();
    expect(within(start).getByRole("button", { name: "Copy the URL of go-group" })).toBeInTheDocument();
    expect(within(start).getByRole("link", { name: "Go user guide" })).toHaveAttribute("href", "/guide/go");
    expect(within(start).getByRole("link", { name: "Maven user guide" })).toHaveAttribute(
      "href",
      "/guide/maven",
    );
  });

  it("lists recently published packages newest first from the search API", async () => {
    renderAt("/");
    const recent = await screen.findByRole("region", { name: "Recently published internal packages" });
    const first = db.components[0]!;
    expect(await within(recent).findByRole("link", { name: first.name })).toHaveAttribute(
      "href",
      `/components/${first.id}`,
    );
    expect(db.requests.some((r) => r.path === "/api/v1/components?limit=8")).toBe(true);
  });

  it("reports an empty or failing recent list", async () => {
    db.components = [];
    renderAt("/");
    expect(await screen.findByText("No packages have been published yet")).toBeInTheDocument();
    server.use(http.get("*/api/v1/components", () => err(503, "unavailable", "down")));
    renderAt("/");
    expect(await screen.findByText(/The service is temporarily unavailable/)).toBeInTheDocument();
  });
});
