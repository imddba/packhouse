import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

const name = "com.company.demo:demo-lib";

function requests(method: string, prefix: string) {
  return db.requests.filter((r) => r.method === method && r.path.startsWith(prefix));
}

describe("version lifecycle", () => {
  it("moves a version to the recycle bin after confirmation and restores it", async () => {
    const { router } = renderAt("/components/11/versions/1.0.0");
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: `Delete ${name} 1.0.0 (move to recycle bin)` }),
    );
    const dialog = screen.getByRole("dialog", { name: `Delete ${name} 1.0.0` });
    expect(within(dialog).getByText(/move to the recycle bin/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(requests("DELETE", "/api/v1/components/11/versions/")).toHaveLength(0);

    await user.click(screen.getByRole("button", { name: `Delete ${name} 1.0.0 (move to recycle bin)` }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Move to recycle bin" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/components/11"));
    expect(requests("DELETE", "/api/v1/components/11/versions/1.0.0")).toHaveLength(1);

    const bin = await screen.findByText("Recycle bin: 2 items");
    const card = bin.closest("[data-slot=card]") ?? bin.parentElement!.parentElement!;
    expect(within(card as HTMLElement).getByText("1.0.0")).toBeInTheDocument();
    expect(within(card as HTMLElement).getAllByText("alice").length).toBeGreaterThan(0);
    await user.click(screen.getByRole("button", { name: `Restore ${name} 1.0.0` }));
    await waitFor(() =>
      expect(requests("POST", "/api/v1/components/11/versions/1.0.0/restore")).toHaveLength(1),
    );
    await waitFor(() => expect(screen.getByText("Recycle bin: 1 item")).toBeInTheDocument());
  });

  it("deprecates with a message and removes the deprecation", async () => {
    db.component.can_deprecate = true;
    renderAt("/components/11");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: `Deprecate ${name} 1.0.0` }));
    const dialog = screen.getByRole("dialog", { name: `Deprecate ${name} 1.0.0` });
    const submit = within(dialog).getByRole("button", { name: "Deprecate" });
    expect(submit).toBeDisabled();
    await user.type(within(dialog).getByLabelText("Message"), "  use 2.0  ");
    await user.click(submit);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(requests("PUT", "/api/v1/components/11/versions/1.0.0/deprecation")[0]?.body).toEqual({
      message: "use 2.0",
    });
    expect(await screen.findByText("Deprecated")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: `Remove the deprecation of ${name} 1.0.0` }));
    await waitFor(() =>
      expect(requests("DELETE", "/api/v1/components/11/versions/1.0.0/deprecation")).toHaveLength(1),
    );
    await waitFor(() => expect(screen.queryByText("Deprecated")).not.toBeInTheDocument());
  });

  it("hides deprecation where the format has none and deletion without permission", async () => {
    db.component.can_delete = false;
    renderAt("/components/11");
    expect((await screen.findAllByRole("link", { name: "1.0.0" })).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: /Deprecate/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /move to recycle bin/ })).not.toBeInTheDocument();
    expect(screen.queryByText(/Recycle bin:/)).not.toBeInTheDocument();
  });

  it("shows dist-tags on the version list and in the tags card", async () => {
    renderAt("/components/11");
    const row = await waitFor(() => {
      const found = screen
        .getAllByRole("link", { name: "1.0.0" })
        .map((l) => l.closest("tr"))
        .find((r) => r !== null);
      if (!found) throw new Error("version row not rendered");
      return found;
    });
    expect(within(row).getByText("latest")).toBeInTheDocument();
    expect(screen.getByText("next")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "1.1.0-rc.1" })).toBeInTheDocument();
  });
});

describe("recycle bin page", () => {
  it("lists deleted versions and files and filters them", async () => {
    renderAt("/recycle-bin?repository=maven-releases");
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: name })).toBeInTheDocument();
    expect(screen.getByText("0.8.0")).toBeInTheDocument();
    expect(screen.getByText("2 files")).toBeInTheDocument();
    expect(screen.getByText("No package")).toBeInTheDocument();
    expect(requests("GET", "/api/v1/recycle-bin")[0]?.path).toContain("repository=maven-releases");
    expect(screen.getAllByLabelText(/More actions for/)).toHaveLength(1);

    await user.type(screen.getByLabelText("Package"), name);
    await user.click(screen.getByRole("button", { name: "Filter" }));
    await waitFor(() =>
      expect(requests("GET", "/api/v1/recycle-bin").some((r) => r.path.includes("package=com.company"))).toBe(
        true,
      ),
    );
    await waitFor(() => expect(screen.queryByText("No package")).not.toBeInTheDocument());
  });

  it("restores a single file", async () => {
    renderAt("/recycle-bin");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Restore readme.txt" }));
    await waitFor(() =>
      expect(requests("POST", "/api/v1/repositories/maven-releases/assets/3/restore")).toHaveLength(1),
    );
    await waitFor(() => expect(screen.queryByText("No package")).not.toBeInTheDocument());
  });

  it("offers immediate purge from the more menu", async () => {
    renderAt("/admin/recycle-bin");
    const user = userEvent.setup();
    await user.click(await screen.findByLabelText("More actions for 0.8.0"));
    await user.click(screen.getByRole("menuitem", { name: "Purge now" }));
    expect(
      screen.getByRole("dialog", { name: `Purge ${name} version 0.8.0 immediately` }),
    ).toBeInTheDocument();
  });

  it("shows an empty recycle bin", async () => {
    db.recycleBin = [];
    renderAt("/recycle-bin");
    expect(await screen.findByText("The recycle bin is empty")).toBeInTheDocument();
  });

  it("is linked from hosted repositories for users who may delete", async () => {
    const { unmount } = renderAt("/repositories/maven-releases");
    expect(await screen.findByRole("link", { name: "Recycle bin" })).toHaveAttribute(
      "href",
      "/recycle-bin?repository=maven-releases",
    );
    unmount();
    db.repositories[0]!.can_delete = false;
    db.repositories[0]!.can_admin = false;
    renderAt("/repositories/maven-releases");
    expect(await screen.findByRole("heading", { name: "maven-releases" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Recycle bin" })).not.toBeInTheDocument();
  });
});
