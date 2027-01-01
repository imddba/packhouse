import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { Repository } from "@/api/client";
import { renderAt } from "@/test/render";
import { db } from "@/test/server";

import { formatNames, formatOf, formats, namespaceFormats, settingsValues, uploadTargets } from ".";

const repo = (name: string) => db.repositories.find((r) => r.name === name)!;

const cargoHosted = (): Repository => ({
  ...repo("go-hosted"),
  name: "cargo-hosted",
  format: "cargo",
  url: "http://localhost/repository/cargo-hosted/",
});

describe("format registry", () => {
  it("registers every format under its own name", () => {
    for (const [key, descriptor] of Object.entries(formats)) {
      expect(descriptor.name).toBe(key);
      expect(formatOf(key)).toBe(descriptor);
    }
  });

  it("falls back to a generic descriptor for unknown formats", () => {
    const cargo = formatOf("cargo");
    expect(cargo.name).toBe("cargo");
    expect(cargo.label).toBe("cargo");
    expect(cargo.UploadForm).toBeUndefined();
    expect(cargo.usageSnippets).toBeUndefined();
    expect(cargo.namespace).toBeUndefined();
    expect(cargo.settings).toBeUndefined();
    expect(cargo.policyKey).toBeUndefined();
    expect(formatOf(undefined).name).toBe("");
    expect(formatOf("toString").name).toBe("toString");
  });

  it("renders the generic setup panel", () => {
    const { SetupPanel } = formatOf("cargo");
    render(<SetupPanel repo={cargoHosted()} canPublish={false} />);
    expect(screen.getByText("Point your client at this repository URL.")).toBeInTheDocument();
    expect(screen.getByText("http://localhost/repository/cargo-hosted/")).toBeInTheDocument();
  });

  it("lists formats reported by the server or the registered ones", () => {
    expect(formatNames(undefined)).toEqual(["maven", "go", "npm"]);
    expect(formatNames([])).toEqual(["maven", "go", "npm"]);
    expect(formatNames(["go", "cargo"])).toEqual(["go", "cargo"]);
    expect(namespaceFormats().map((f) => f.name)).toEqual(["maven", "go", "npm"]);
  });

  it("builds form values for every format with settings", () => {
    expect(settingsValues(undefined)).toEqual({
      maven: { versionPolicy: "release" },
      go: { sumdbName: "", sumdbUrl: "" },
      npm: { allowedScopes: "", allowUnscoped: "true" },
    });
  });

  it("selects upload targets", () => {
    expect(uploadTargets(db.repositories).map((r) => r.name)).toEqual([
      "maven-releases",
      "maven-public",
      "go-hosted",
      "go-group",
    ]);
    const goHosted = repo("go-hosted");
    expect(uploadTargets([{ ...goHosted, write_policy: "read_only" }])).toEqual([]);
    expect(uploadTargets([{ ...goHosted, format: "cargo" }])).toEqual([]);
    expect(uploadTargets([{ ...goHosted, can_write: false }])).toEqual([]);
    expect(uploadTargets([{ ...repo("go-group"), write_member: undefined }])).toEqual([]);
    expect(uploadTargets([repo("go-proxy")])).toEqual([]);
    expect(uploadTargets(undefined)).toEqual([]);
  });

  it("shows a repository of an unknown format without crashing", async () => {
    db.repositories = [...db.repositories, cargoHosted()];
    renderAt("/repositories/cargo-hosted");
    expect(await screen.findByText("Point your client at this repository URL.")).toBeInTheDocument();
    expect(screen.getByText("cargo")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Upload" })).toHaveLength(1);
  });

  it("hides the usage snippet of a component in an unknown format", async () => {
    db.component = { ...db.component, format: "cargo", name: "left-pad" };
    renderAt("/components/11");
    expect(await screen.findByRole("heading", { name: "left-pad" })).toBeInTheDocument();
    expect(screen.queryByText("Dependency")).not.toBeInTheDocument();
  });

  it("creates a repository of a format the portal does not know", async () => {
    db.systemInfo = { ...db.systemInfo, formats: ["maven", "go", "cargo"] };
    renderAt("/admin/repositories/new");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "cargo-proxy");
    await screen.findByRole("option", { name: "cargo" });
    await user.selectOptions(screen.getByLabelText("Format"), "cargo");
    expect(screen.queryByLabelText("Version policy")).not.toBeInTheDocument();
    expect(screen.getByText("One glob per line. Empty means unrestricted.")).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Type"), "proxy");
    expect(screen.getByLabelText("Upstream URL")).toHaveAttribute("placeholder", "https://");
    await user.type(screen.getByLabelText("Upstream URL"), "https://index.crates.io");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByRole("heading", { name: "Repositories" });
    const req = db.requests.find((r) => r.method === "POST" && r.path === "/api/v1/repositories");
    expect(req?.body).toMatchObject({ name: "cargo-proxy", format: "cargo", type: "proxy" });
    expect(req?.body).not.toHaveProperty("settings");
  });
});
