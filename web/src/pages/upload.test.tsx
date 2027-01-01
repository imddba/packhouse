import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

describe("upload", () => {
  it("lists only repositories of formats with a portal upload form", async () => {
    db.repositories = [
      ...db.repositories,
      { ...db.repositories.find((r) => r.name === "go-hosted")!, name: "cargo-hosted", format: "cargo" },
    ];
    renderAt("/upload?repository=cargo-hosted");
    const target = await screen.findByLabelText("Target repository");
    expect(target).toHaveValue("maven-releases");
    expect(screen.queryByRole("option", { name: /cargo-hosted/ })).not.toBeInTheDocument();
    expect(screen.getByRole("option", { name: "go-group → go-hosted (go)" })).toBeInTheDocument();
    await userEvent.setup().selectOptions(target, "maven-public");
    expect(screen.getByLabelText("groupId")).toBeInTheDocument();
  });

  it("explains when there is no upload target", async () => {
    db.repositories = db.repositories.map((r) => ({ ...r, can_write: false }));
    renderAt("/upload");
    expect(await screen.findByText(/There is no repository you can upload to/)).toBeInTheDocument();
  });

  it("redirects anonymous users", async () => {
    db.session = null;
    const { router } = renderAt("/upload");
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
  });
});
