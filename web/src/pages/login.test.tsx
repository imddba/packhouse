import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

import { safeNext } from "./login";

describe("login", () => {
  it("logs in and follows the next parameter", async () => {
    db.session = null;
    const { router } = renderAt("/login?next=/tokens");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Username"), "bob");
    await user.type(screen.getByLabelText("Password"), "secret");
    await user.click(screen.getByRole("button", { name: "Log in" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/tokens"));
    const login = db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/session");
    expect(login?.headers.get("X-Pkg-Client")).toBe("portal");
  });

  it("shows an error for wrong credentials and validates required fields", async () => {
    db.session = null;
    renderAt("/login");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Log in" }));
    expect(await screen.findAllByText("Required")).toHaveLength(2);
    await user.type(screen.getByLabelText("Username"), "bob");
    await user.type(screen.getByLabelText("Password"), "wrong");
    await user.click(screen.getByRole("button", { name: "Log in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Wrong username or password");
  });

  it("sends users who must change their password to the password page", async () => {
    db.session = null;
    const { router } = renderAt("/login");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Username"), "fresh");
    await user.type(screen.getByLabelText("Password"), "secret");
    await user.click(screen.getByRole("button", { name: "Log in" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/password"));
    expect(await screen.findByText("You must change your password before continuing.")).toBeInTheDocument();
  });

  it("only follows same-origin relative next targets", () => {
    expect(safeNext("/upload")).toBe("/upload");
    expect(safeNext("//evil.example")).toBe("/");
    expect(safeNext("https://evil.example")).toBe("/");
    expect(safeNext(null)).toBe("/");
  });
});
