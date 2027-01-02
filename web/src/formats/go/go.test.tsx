import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

import { go } from ".";
import { toSettings, toValues } from "./settings";

const repo = (name: string) => db.repositories.find((r) => r.name === name)!;

describe("go format", () => {
  it("builds the go get usage snippet", () => {
    expect(go.usageSnippets?.("git.example.com/team/lib", "v1.2.3").map((s) => s.code)).toEqual([
      "go get git.example.com/team/lib@v1.2.3",
    ]);
  });

  it("round-trips repository settings", () => {
    expect(toValues(undefined)).toEqual({ sumdbName: "", sumdbUrl: "" });
    const proxy = repo("go-proxy");
    expect(toValues(proxy.settings)).toEqual({
      sumdbName: "sum.golang.org",
      sumdbUrl: "https://sum.golang.org",
    });
    expect(toSettings(toValues(proxy.settings), "proxy")).toEqual(proxy.settings);
    expect(toSettings({ sumdbName: " s ", sumdbUrl: " https://s " }, "proxy")).toEqual({
      go: { sumdb_name: "s", sumdb_url: "https://s" },
    });
    expect(toSettings({}, "proxy")).toEqual({ go: { sumdb_name: "", sumdb_url: "" } });
    expect(toSettings(toValues(undefined), "hosted")).toBeUndefined();
    expect(toSettings(toValues(undefined), "group")).toBeUndefined();
  });

  it("shows the Go client setup for a hosted Go repository", async () => {
    renderAt("/repositories/go-hosted");
    expect(
      await screen.findByText(
        "go env -w GOPROXY=http://localhost:8080/repository/go-hosted/ go env -w GONOSUMDB=git.example.com/team,git.example.com/infra",
        { normalizer: (s) => s.replace(/\s+/g, " ").trim() },
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Run these commands to resolve Go modules through this repository."),
    ).toBeInTheDocument();
    expect(screen.queryByText(/<distributionManagement>/)).not.toBeInTheDocument();
    expect(await screen.findByText(/point GOPROXY at the group go-group/)).toBeInTheDocument();
    expect(screen.getByText(/GOPROXY must list only this platform/)).toBeInTheDocument();
    expect(screen.getByText(/GOPRIVATE or GONOPROXY/)).toBeInTheDocument();
    expect(await screen.findByText("machine localhost login admin password <token>")).toBeInTheDocument();
    expect(screen.getByText(/packhouse go-publish/)).toHaveTextContent(
      "--repository http://localhost:8080/repository/go-hosted/",
    );
    expect(screen.getByText(/Replace <token> with a token/)).toBeInTheDocument();
    expect(screen.getByText(/curl -fLo packhouse/)).toHaveTextContent(
      'curl -fLo packhouse "http://localhost/downloads/packhouse-$(go env GOOS)-$(go env GOARCH)"',
    );
    expect(screen.getByRole("link", { name: "packhouse-darwin-arm64" })).toHaveAttribute(
      "href",
      "/downloads/packhouse-darwin-arm64",
    );
    expect(screen.queryByText(/Replace git.example.com/)).not.toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Upload" })).toHaveLength(2);
  });

  it("derives GONOSUMDB from the hosted members of a Go group", async () => {
    renderAt("/repositories/go-group");
    expect(
      await screen.findByText(/GONOSUMDB=git\.example\.com\/team,git\.example\.com\/infra/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/point GOPROXY at the group/)).not.toBeInTheDocument();
    expect(screen.getByText(/packhouse go-publish/)).toHaveTextContent("go-group");
  });

  it("uses a placeholder prefix for a Go proxy and hides publishing", async () => {
    db.session = null;
    renderAt("/repositories/go-proxy");
    expect(await screen.findByText(/GONOSUMDB=git\.example\.com$/m)).toBeInTheDocument();
    expect(
      screen.getByText(/Replace git.example.com with your internal module prefixes/),
    ).toBeInTheDocument();
    expect(screen.getByText("machine localhost login token password <token>")).toBeInTheDocument();
    expect(screen.queryByText(/packhouse go-publish/)).not.toBeInTheDocument();
    expect(screen.queryByText(/curl -fLo packhouse/)).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Upload" })).not.toBeInTheDocument();
  });

  it("falls back to approved Go namespaces when no allowed module names are set", async () => {
    db.namespaces.push({
      id: 3,
      format: "go",
      prefix: "git.corp.example/platform/",
      owner_group: "platform",
      status: "approved",
      requested_by: "admin",
      reviewed_by: "admin",
      created_at: "2026-01-01T00:00:00Z",
      updated_at: "2026-01-01T00:00:00Z",
    });
    renderAt("/repositories/go-proxy");
    expect(await screen.findByText(/GONOSUMDB=git\.corp\.example\/platform$/m)).toBeInTheDocument();
    expect(screen.queryByText(/team-a/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Replace git.example.com/)).not.toBeInTheDocument();
  });

  it("creates a Go proxy with checksum database settings", async () => {
    const { router } = renderAt("/admin/repositories/new");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "go-proxy-2");
    await user.selectOptions(screen.getByLabelText("Type"), "proxy");
    expect(screen.getByLabelText("Upstream URL")).toHaveAttribute(
      "placeholder",
      "https://repo1.maven.org/maven2/",
    );
    expect(screen.queryByLabelText("Checksum database name")).not.toBeInTheDocument();
    await screen.findByRole("option", { name: "go" });
    await user.selectOptions(screen.getByLabelText("Format"), "go");
    expect(screen.getByLabelText("Upstream URL")).toHaveAttribute("placeholder", "https://proxy.golang.org");
    expect(
      screen.getByText("Served to go clients under /sumdb/; defaults to sum.golang.org."),
    ).toBeInTheDocument();
    await user.type(screen.getByLabelText("Upstream URL"), "https://goproxy.example");
    await user.type(screen.getByLabelText("Checksum database URL"), "https://sum.example");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/repositories"));
    const req = db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/repositories");
    expect(req?.body).toMatchObject({
      name: "go-proxy-2",
      format: "go",
      type: "proxy",
      proxy: { upstream_url: "https://goproxy.example" },
      settings: { go: { sumdb_name: "", sumdb_url: "https://sum.example" } },
    });
    expect(req?.body).not.toHaveProperty("proxy.sumdb_url");
  });

  it("edits the checksum database of a Go proxy", async () => {
    const { router } = renderAt("/admin/repositories/go-proxy/edit");
    const user = userEvent.setup();
    const name = await screen.findByLabelText("Checksum database name");
    expect(name).toHaveValue("sum.golang.org");
    await user.clear(name);
    await user.type(name, "sum.example");
    await user.click(screen.getByRole("button", { name: "Save repository settings" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/admin/repositories"));
    const req = db.requests.find((r) => r.method === "PUT");
    expect(req?.body).toMatchObject({
      settings: { go: { sumdb_name: "sum.example", sumdb_url: "https://sum.golang.org" } },
    });
  });

  it("hides the version policy for Go hosted repositories", async () => {
    renderAt("/admin/repositories/new");
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Version policy")).toBeInTheDocument();
    await screen.findByRole("option", { name: "go" });
    await user.selectOptions(screen.getByLabelText("Format"), "go");
    expect(screen.queryByLabelText("Version policy")).not.toBeInTheDocument();
    expect(screen.getByText(/git.example.com\/team\/\*/)).toBeInTheDocument();
  });

  it("suggests a module path prefix for namespaces", async () => {
    renderAt("/namespaces");
    const user = userEvent.setup();
    await user.selectOptions(await screen.findByLabelText("Format"), "go");
    expect(screen.getByLabelText("Prefix")).toHaveAttribute("placeholder", "git.example.com/team/");
    expect(screen.getByText("Module path prefix, e.g. git.example.com/")).toBeInTheDocument();
  });
});
