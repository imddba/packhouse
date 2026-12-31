import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { adminSession, db } from "@/test/server";

describe("layout", () => {
  it("switches language and logs out", async () => {
    const { router } = renderAt("/repositories");
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: "Admin" })).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Language"), "zh-CN");
    expect(await screen.findByRole("link", { name: "仓库" })).toBeInTheDocument();
    expect(localStorage.getItem("packhouse.language")).toBe("zh-CN");
    await user.selectOptions(screen.getByLabelText("语言"), "en");
    await user.click(screen.getByRole("button", { name: "Log out" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
    expect(db.session).toBeNull();
  });

  it("offers login to anonymous visitors and handles unknown routes", async () => {
    db.session = null;
    const { router } = renderAt("/nowhere");
    expect(await screen.findByText("Not found")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Log in" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
    expect(screen.queryByRole("link", { name: "Tokens" })).not.toBeInTheDocument();
  });

  it("links the user name to the password page only for local accounts", async () => {
    db.session = { ...adminSession, source: "oidc", display_name: "Single Sign" };
    renderAt("/repositories");
    expect(await screen.findByText("Single Sign")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Single Sign" })).not.toBeInTheDocument();
  });

  it("redirects the root to repositories", async () => {
    const { router } = renderAt("/");
    await waitFor(() => expect(router.state.location.pathname).toBe("/repositories"));
  });
});
