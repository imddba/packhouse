import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { adminSession, db } from "@/test/server";

describe("password", () => {
  it("forces the password change and then continues", async () => {
    db.session = { ...adminSession, must_change_password: true };
    const { router } = renderAt("/repositories");
    await waitFor(() => expect(router.state.location.pathname).toBe("/password"));
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Current password"), "secret");
    await user.type(screen.getByLabelText("New password"), "short");
    await user.type(screen.getByLabelText("Confirm new password"), "different");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByText("At least 12 characters")).toBeInTheDocument();
    expect(screen.getByText("Passwords do not match")).toBeInTheDocument();
    await user.clear(screen.getByLabelText("New password"));
    await user.type(screen.getByLabelText("New password"), "a-long-new-password");
    await user.clear(screen.getByLabelText("Confirm new password"));
    await user.type(screen.getByLabelText("Confirm new password"), "a-long-new-password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/repositories"));
  });

  it("reports a wrong current password", async () => {
    renderAt("/password");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Current password"), "nope");
    await user.type(screen.getByLabelText("New password"), "a-long-new-password");
    await user.type(screen.getByLabelText("Confirm new password"), "a-long-new-password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
  });

  it("redirects anonymous users to login", async () => {
    db.session = null;
    const { router } = renderAt("/tokens");
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
    expect(router.state.location.search).toBe("?next=%2Ftokens");
  });
});
