import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { adminSession, db } from "@/test/server";

import { toInput, toValues } from "./admin-repository-form";

describe("admin", () => {
  it("is hidden from non-admins", async () => {
    db.session = { ...adminSession, admin: false };
    renderAt("/admin/users");
    expect(await screen.findByText("You do not have permission to do this")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Admin" })).not.toBeInTheDocument();
  });

  it("shows repository contents and which hosted repositories are not counted yet", async () => {
    renderAt("/admin/repositories");
    const releases = (await screen.findByRole("cell", { name: "maven-releases" })).closest("tr");
    const snapshots = screen.getByRole("cell", { name: "maven-snapshots" }).closest("tr");
    const central = screen.getByRole("cell", { name: "maven-central" }).closest("tr");
    expect(within(releases as HTMLElement).getByText(/3 packages, 12 files/)).toBeInTheDocument();
    expect(within(snapshots as HTMLElement).getByText("Counting…")).toBeInTheDocument();
    expect(within(central as HTMLElement).queryByText("Counting…")).not.toBeInTheDocument();
  });

  it("joins the default group when creating a hosted repository and lists the groups of an existing one", async () => {
    const { router } = renderAt("/admin/repositories/new");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "go-private");
    await user.selectOptions(screen.getByLabelText("Format"), "go");
    expect(await screen.findByRole("checkbox", { name: "go-group" })).toBeChecked();
    await user.selectOptions(screen.getByLabelText("Format"), "maven");
    const mavenGroup = await screen.findByRole("checkbox", { name: "maven-public" });
    expect(mavenGroup).toBeChecked();
    await user.click(mavenGroup);
    await user.selectOptions(screen.getByLabelText("Format"), "go");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/repositories"));
    const req = db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/repositories");
    expect(req?.body).toMatchObject({ name: "go-private", format: "go", groups: ["go-group"] });
    expect(db.repositories.find((r) => r.name === "go-group")?.members).toContain("go-private");

    renderAt("/admin/repositories/maven-releases/edit");
    expect(await screen.findByText("Included in groups")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "maven-public" })).toHaveAttribute(
      "href",
      "/admin/repositories/maven-public/edit",
    );
  });

  it("creates a hosted repository", async () => {
    const { router } = renderAt("/admin/repositories");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "New repository" }));
    await user.type(await screen.findByLabelText("Name"), "team-releases");
    await user.selectOptions(screen.getByLabelText("Write policy"), "allow_redeploy");
    await user.type(screen.getByLabelText("Allowed names"), "com/team/*");
    await user.type(screen.getByLabelText("Max file size (MiB)"), "10");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/repositories"));
    const req = db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/repositories");
    expect(req?.body).toMatchObject({
      name: "team-releases",
      type: "hosted",
      write_policy: "allow_redeploy",
      allowed_names: ["com/team/*"],
      max_file_size: 10 * 1024 * 1024,
      upstream_name_check: true,
    });
  });

  it("turns off the upstream name check of a hosted repository", async () => {
    const { router } = renderAt("/admin/repositories/maven-releases/edit");
    const user = userEvent.setup();
    const check = await screen.findByLabelText("Check upstream for the same package name before publishing");
    expect(check).toBeChecked();
    expect(
      screen.getByText(
        "When a new package name is published for the first time outside the registered namespaces, reject it if an upstream already has a package with that name.",
      ),
    ).toBeInTheDocument();
    await user.click(check);
    await user.click(screen.getByRole("button", { name: "Save repository settings" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/repositories"));
    const req = db.requests.find((r) => r.method === "PUT");
    expect(req?.body).toMatchObject({ upstream_name_check: false });
    expect(db.repositories[0]?.upstream_name_check).toBe(false);
  });

  it("creates a proxy repository with authentication and reports conflicts", async () => {
    renderAt("/admin/repositories/new");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "maven-central");
    await user.selectOptions(screen.getByLabelText("Type"), "proxy");
    await user.type(screen.getByLabelText("Upstream URL"), "https://up.example/m2/");
    await user.selectOptions(screen.getByLabelText("Upstream authentication"), "basic");
    await user.type(screen.getByLabelText("Username"), "u");
    await user.type(screen.getByLabelText("Password or token"), "p");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("repository exists");
    await user.selectOptions(screen.getByLabelText("Upstream authentication"), "header");
    expect(screen.getByLabelText("Header name")).toBeInTheDocument();
  });

  it("edits group members and the write member", async () => {
    const { router } = renderAt("/admin/repositories/maven-public/edit");
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Name")).toBeDisabled();
    expect(screen.getByLabelText("Write member")).toHaveValue("maven-releases");
    await user.click(screen.getByRole("button", { name: "Move maven-central up" }));
    await user.click(screen.getByRole("button", { name: "Remove maven-releases" }));
    await user.selectOptions(screen.getByLabelText("Add member"), "maven-snapshots");
    await user.click(screen.getByRole("button", { name: "Move maven-central down" }));
    await user.selectOptions(screen.getByLabelText("Write member"), "maven-snapshots");
    await user.click(screen.getByRole("button", { name: "Save repository settings" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/repositories"));
    const req = db.requests.find((r) => r.method === "PUT");
    expect(req?.body).toMatchObject({
      members: ["maven-snapshots", "maven-central"],
      write_member: "maven-snapshots",
    });
  });

  it("deletes a repository", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    renderAt("/admin/repositories");
    const row = (await screen.findByText("maven-snapshots")).closest("tr") as HTMLElement;
    const user = userEvent.setup();
    await user.click(within(row).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByText("maven-snapshots")).not.toBeInTheDocument());
  });

  it("converts repository form values", () => {
    const values = toValues(db.repositories[2]);
    expect(values.upstreamUrl).toBe("https://repo1.maven.org/maven2/");
    expect(toInput({ ...values, metadataTtl: "10" }, []).proxy?.metadata_ttl_seconds).toBe(10);
    expect(toValues().type).toBe("hosted");
    expect(toInput(toValues(db.repositories[0]), []).max_file_size).toBeUndefined();
    const goHosted = toInput(toValues(db.repositories.find((r) => r.name === "go-hosted")), []);
    expect(goHosted.settings).toBeUndefined();
    expect(goHosted.allowed_names).toEqual(["git.example.com/team/*", "git.example.com/infra/..."]);
    const goProxy = toValues(db.repositories.find((r) => r.name === "go-proxy"));
    expect(goProxy.settings.go?.sumdbName).toBe("sum.golang.org");
    expect(values.settings.maven?.versionPolicy).toBe("release");
    expect(toInput(goProxy, []).settings).toEqual({
      go: { sumdb_name: "sum.golang.org", sumdb_url: "https://sum.golang.org" },
    });
    expect(toInput(values, [])).not.toHaveProperty("settings.go");
    expect(toValues().upstreamNameCheck).toBe(true);
    expect(toValues({ ...db.repositories[0]!, upstream_name_check: false }).upstreamNameCheck).toBe(false);
    expect(toInput(values, [])).not.toHaveProperty("upstream_name_check");
  });

  it("manages users", async () => {
    const prompt = vi.spyOn(window, "prompt");
    renderAt("/admin/users");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Username"), "carol");
    await user.type(screen.getByLabelText("Initial password"), "short");
    await user.type(screen.getByLabelText("Groups"), "team-a, team-b");
    await user.click(screen.getByRole("button", { name: "Create user" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("password too short");
    await user.clear(screen.getByLabelText("Initial password"));
    await user.type(screen.getByLabelText("Initial password"), "a-long-password");
    await user.click(screen.getByRole("button", { name: "Create user" }));
    expect(await screen.findByText("carol")).toBeInTheDocument();
    expect(
      db.requests.findLast((r) => r.path === "/api/v1/users" && r.method === "POST")?.body,
    ).toMatchObject({
      groups: ["team-a", "team-b"],
    });

    const row = screen.getByText("alice").closest("tr") as HTMLElement;
    prompt.mockReturnValueOnce("team-a, ops");
    await user.click(within(row).getByRole("button", { name: "Groups" }));
    expect(await within(row).findByText("ops")).toBeInTheDocument();
    prompt.mockReturnValueOnce("another-long-password");
    await user.click(within(row).getByRole("button", { name: "Reset password" }));
    expect(await within(row).findByText("Password reset")).toBeInTheDocument();
    await user.click(within(row).getByRole("button", { name: "Disable" }));
    expect(await within(row).findByText("Disabled")).toBeInTheDocument();
    await user.type(screen.getByLabelText("Filter by username"), "ali");
    await waitFor(() => expect(db.requests.some((r) => r.path.includes("q=ali"))).toBe(true));
  });

  it("shows the account source and hides local-only actions for SSO users", async () => {
    renderAt("/admin/users");
    const row = (await screen.findByText("sso-bob")).closest("tr") as HTMLElement;
    expect(within(row).getByText("SSO")).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Groups" })).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Reset password" })).not.toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Disable" })).toBeInTheDocument();
    const local = screen.getByText("alice").closest("tr") as HTMLElement;
    expect(within(local).getByText("Local")).toBeInTheDocument();
  });

  it("switches login methods", async () => {
    renderAt("/admin/users");
    const user = userEvent.setup();
    const local = await screen.findByLabelText("Username and password (local accounts)");
    const sso = screen.getByLabelText("Single sign-on (OIDC)");
    expect(screen.getByText(/The emergency administrator rescue/)).toBeInTheDocument();
    const save = screen.getAllByRole("button", { name: "Save" })[0]!;
    expect(save).toBeDisabled();
    await user.click(local);
    await user.click(sso);
    await user.click(save);
    expect(await screen.findByText("at least one login method must stay switched on")).toBeInTheDocument();
    await user.click(sso);
    await user.click(save);
    await waitFor(() => expect(db.authSettings.login_methods).toEqual({ local: false, oidc: true }));
    expect(
      db.requests.findLast((r) => r.method === "PUT" && r.path === "/api/v1/settings/auth")?.body,
    ).toEqual({
      local: false,
      oidc: true,
    });
    await waitFor(() => expect(save).toBeDisabled());
  });

  it("cannot switch on single sign-on when the server lacks it", async () => {
    db.authSettings = { login_methods: { local: true, oidc: false }, oidc_configured: false };
    renderAt("/admin/users");
    expect(await screen.findByLabelText("Single sign-on (OIDC)")).toBeDisabled();
    expect(
      screen.getByText("Single sign-on is not configured on the server (auth.oidc.*)."),
    ).toBeInTheDocument();
  });

  it("manages grants", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    renderAt("/admin/grants");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Subject"), "team-b");
    await user.selectOptions(screen.getByLabelText("Action"), "delete");
    await user.selectOptions(screen.getByLabelText("Repository"), "maven-releases");
    await user.type(screen.getByLabelText("Path prefix"), "com/team/");
    await user.click(screen.getByRole("button", { name: "Add grant" }));
    expect(await screen.findByText("team-b", { selector: "td span" })).toBeInTheDocument();
    expect(db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/grants")?.body).toEqual({
      subject_type: "group",
      subject: "team-b",
      repository: "maven-releases",
      path_prefix: "com/team/",
      action: "delete",
    });
    const row = screen.getByText("team-a", { selector: "td span" }).closest("tr") as HTMLElement;
    await user.click(within(row).getByRole("button", { name: "Delete" }));
    await waitFor(() =>
      expect(screen.queryByText("team-a", { selector: "td span" })).not.toBeInTheDocument(),
    );
  });

  it("shows grants and audit empty states", async () => {
    db.grants = [];
    db.audit = [];
    const { unmount } = renderAt("/admin/grants");
    expect(await screen.findByText("No grants yet")).toBeInTheDocument();
    unmount();
    renderAt("/admin/audit");
    expect(await screen.findByText("No audit entries")).toBeInTheDocument();
  });

  it("shows the audit log", async () => {
    db.audit.push({
      occurred_at: "2026-12-31T11:00:00Z",
      actor: "bob",
      remote_addr: "10.0.0.1",
      action: "login",
      result: "failure",
    });
    renderAt("/admin");
    await userEvent.setup().click(await screen.findByRole("link", { name: "Audit log" }));
    expect(await screen.findByRole("cell", { name: "Upload" })).toBeInTheDocument();
    expect(screen.getByText("maven-releases / a/b.jar")).toBeInTheDocument();
    expect(screen.getByText("Failure", { selector: "td span" })).toBeInTheDocument();
  });

  it("filters the audit log, expands details and exports the filtered range", async () => {
    db.audit.push(
      {
        occurred_at: "2026-12-31T11:00:00Z",
        actor: "bob",
        action: "upload",
        repository: "maven-releases",
        result: "failure",
        details: { code: "conflict", reason: "file already exists", request_id: "req-42", extra: 1 },
      },
      { occurred_at: "2026-12-30T11:00:00Z", actor: "bob", action: "future_action", result: "success" },
    );
    const { router } = renderAt("/admin/audit");
    const user = userEvent.setup();
    expect(await screen.findByText("future_action")).toBeInTheDocument();
    await user.type(screen.getByLabelText("Actor"), "bob");
    await user.selectOptions(screen.getByLabelText("Result"), "failure");
    await user.click(screen.getByRole("button", { name: "Filter" }));
    await waitFor(() => expect(screen.queryByText("future_action")).not.toBeInTheDocument());
    expect(router.state.location.search).toBe("?actor=bob&result=failure");
    expect(db.requests.some((r) => r.path.startsWith("/api/v1/audit?actor=bob&result=failure"))).toBe(true);
    expect(screen.getByRole("link", { name: "Export CSV" })).toHaveAttribute(
      "href",
      "http://localhost:3000/api/v1/audit/export?actor=bob&result=failure",
    );
    await user.click(screen.getByRole("button", { name: "Show details" }));
    expect(screen.getByText("file already exists")).toBeInTheDocument();
    expect(screen.getByText("req-42")).toBeInTheDocument();
    expect(screen.getByText(/"extra": 1/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Hide details" }));
    expect(screen.queryByText("req-42")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Reset" }));
    expect(await screen.findByText("future_action")).toBeInTheDocument();
    expect(router.state.location.search).toBe("");
  });
});
