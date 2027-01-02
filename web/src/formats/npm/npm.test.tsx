import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { Repository } from "@/api/client";
import { renderAt } from "@/test/render";
import { db } from "@/test/server";

import { npm } from ".";
import { toSettings, toValues } from "./settings";
import { npmrcSnippet, packageOfPath, publishConfigSnippet, registryKey } from "./snippets";

const base = (name: string, type: Repository["type"]): Repository => ({
  name,
  format: "npm",
  type,
  url: `http://localhost:8080/repository/${name}/`,
  visibility: "public",
  can_write: true,
  can_admin: true,
  migration_state: "local",
  created_at: "2026-12-31T10:00:00Z",
});

function addNpmRepositories() {
  db.systemInfo.formats = [...(db.systemInfo.formats ?? []), "npm"];
  db.repositories.push(
    {
      ...base("npm-hosted", "hosted"),
      write_policy: "deny_redeploy",
      settings: { npm: { allowed_scopes: ["@company"], allow_unscoped: false } },
    },
    {
      ...base("npm-proxy", "proxy"),
      can_write: false,
      proxy: { upstream_url: "https://registry.npmjs.org", mode: "online", auth_type: "" },
    },
    {
      ...base("npm-group", "group"),
      members: ["npm-hosted", "npm-proxy"],
      write_member: "npm-hosted",
      same_name_shield: true,
      same_name_shield_exceptions: ["@vendor/*"],
    },
  );
}

const normalize = (s: string) => s.replace(/\s+/g, " ").trim();

describe("npm format", () => {
  it("builds client snippets", () => {
    expect(npm.usageSnippets?.("@company/ui", "1.2.0").map((s) => [s.id, s.code])).toEqual([
      ["npm", "npm install @company/ui@1.2.0"],
      ["pnpm", "pnpm add @company/ui@1.2.0"],
      ["yarn", "yarn add @company/ui@1.2.0"],
    ]);
    expect(registryKey("https://pkg.example.com/repository/npm-group/")).toBe(
      "//pkg.example.com/repository/npm-group/",
    );
    expect(registryKey("http://localhost:8080/repository/npm-group")).toBe(
      "//localhost:8080/repository/npm-group/",
    );
    expect(registryKey("not a url")).toBe("not a url");
    expect(npmrcSnippet("http://h/repository/npm-group/")).toBe(
      "registry=http://h/repository/npm-group/\n//h/repository/npm-group/:_authToken=${PKG_TOKEN}",
    );
    expect(npmrcSnippet("http://h/r/", "@company")).toContain("@company:registry=http://h/r/");
    expect(publishConfigSnippet("http://h/r/")).toContain('"registry": "http://h/r/"');
    expect(packageOfPath("@company/ui/-/ui-1.2.0.tgz")).toBe("@company/ui");
    expect(packageOfPath("left-pad/-/left-pad-1.0.0.tgz")).toBe("left-pad");
    expect(packageOfPath("nothing")).toBe("");
    expect(packageOfPath(undefined)).toBe("");
    expect(npm.sameNameShield).toBe(true);
  });

  it("round-trips repository settings", () => {
    expect(toValues(undefined)).toEqual({ allowedScopes: "", allowUnscoped: "true" });
    const settings = { npm: { allowed_scopes: ["@company", "@team"], allow_unscoped: false } };
    expect(toValues(settings)).toEqual({ allowedScopes: "@company\n@team", allowUnscoped: "false" });
    expect(toSettings(toValues(settings), "hosted")).toEqual(settings);
    expect(toSettings({ allowedScopes: " @a, @b\n\n@c ", allowUnscoped: "true" }, "hosted")).toEqual({
      npm: { allowed_scopes: ["@a", "@b", "@c"], allow_unscoped: true },
    });
    expect(toSettings({}, "hosted")).toEqual({ npm: { allowed_scopes: [], allow_unscoped: true } });
    expect(toSettings(toValues(undefined), "proxy")).toBeUndefined();
    expect(toSettings(toValues(undefined), "group")).toBeUndefined();
  });

  it("shows the npm client setup for a hosted repository", async () => {
    addNpmRepositories();
    renderAt("/repositories/npm-hosted");
    expect(
      await screen.findByText(
        "registry=http://localhost:8080/repository/npm-hosted/ //localhost:8080/repository/npm-hosted/:_authToken=${PKG_TOKEN}",
        { normalizer: normalize },
      ),
    ).toBeInTheDocument();
    expect(await screen.findByText(/use the group npm-group/)).toBeInTheDocument();
    expect(screen.getByText(/npm login and npm token are not supported/)).toBeInTheDocument();
    expect(screen.getByText(/"publishConfig"/)).toHaveTextContent(
      "http://localhost:8080/repository/npm-hosted/",
    );
    expect(screen.getByText(/register it on the Namespaces page/)).toBeInTheDocument();
  });

  it("publishes through a group with a write member and hides publishing for proxies", async () => {
    addNpmRepositories();
    const { unmount } = renderAt("/repositories/npm-group");
    expect(await screen.findByText(/"publishConfig"/)).toHaveTextContent("npm-group");
    expect(screen.queryByText(/use the group/)).not.toBeInTheDocument();
    unmount();
    renderAt("/repositories/npm-proxy");
    expect(
      await screen.findByText(/registry=http:\/\/localhost:8080\/repository\/npm-proxy\//),
    ).toBeInTheDocument();
    expect(screen.queryByText(/"publishConfig"/)).not.toBeInTheDocument();
  });

  it("creates an npm hosted repository with scope settings", async () => {
    addNpmRepositories();
    const { router } = renderAt("/admin/repositories/new");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "npm-internal");
    await screen.findByRole("option", { name: "npm" });
    await user.selectOptions(screen.getByLabelText("Format"), "npm");
    expect(screen.queryByLabelText("Version policy")).not.toBeInTheDocument();
    expect(screen.getByText(/@company\/\*/)).toBeInTheDocument();
    await user.type(screen.getByLabelText("Allowed scopes"), "@company");
    await user.selectOptions(screen.getByLabelText("Unscoped packages"), "false");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/repositories"));
    const req = db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/repositories");
    expect(req?.body).toMatchObject({
      name: "npm-internal",
      format: "npm",
      type: "hosted",
      settings: { npm: { allowed_scopes: ["@company"], allow_unscoped: false } },
    });
  });

  it("edits the same-name shield of an npm group", async () => {
    addNpmRepositories();
    const { router } = renderAt("/admin/repositories/npm-group/edit");
    const user = userEvent.setup();
    const shield = await screen.findByLabelText("Same-name shield");
    expect(shield).toHaveValue("on");
    expect(screen.getByLabelText("Shield exceptions")).toHaveValue("@vendor/*");
    await user.selectOptions(shield, "off");
    await user.clear(screen.getByLabelText("Shield exceptions"));
    await user.click(screen.getByRole("button", { name: "Save repository settings" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/repositories"));
    const req = db.requests.find((r) => r.method === "PUT");
    expect(req?.body).toMatchObject({ same_name_shield: false, same_name_shield_exceptions: [] });
  });

  it("suggests an npm scope for namespaces", async () => {
    addNpmRepositories();
    renderAt("/namespaces");
    const user = userEvent.setup();
    await screen.findByRole("option", { name: "npm" });
    await user.selectOptions(await screen.findByLabelText("Format"), "npm");
    expect(screen.getByLabelText("Prefix")).toHaveAttribute("placeholder", "@company");
    expect(screen.getByText("npm scope, e.g. @company")).toBeInTheDocument();
  });
});
