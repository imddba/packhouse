import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { captureUpload } from "@/test/multipart";
import { renderAt } from "@/test/render";
import { asset, db } from "@/test/server";

import { buildNpmForm } from "./upload";

const uploaded = { repository: "npm-hosted", assets: [asset("@company/ui/-/ui-1.2.0.tgz", 3)] };

function addNpmRepositories() {
  const hosted = db.repositories.find((r) => r.name === "go-hosted")!;
  db.repositories.push(
    {
      ...hosted,
      name: "npm-hosted",
      format: "npm",
      url: "http://localhost/repository/npm-hosted/",
      allowed_names: [],
    },
    {
      ...hosted,
      name: "npm-group",
      format: "npm",
      type: "group",
      url: "http://localhost/repository/npm-group/",
      members: ["npm-hosted"],
      write_member: "npm-hosted",
    },
  );
}

describe("npm upload form", () => {
  it("builds the multipart form with the tarball as the last part", () => {
    const tgz = new File(["t"], "ui-1.2.0.tgz");
    const form = buildNpmForm(" beta ", tgz);
    expect([...form.keys()]).toEqual(["tag", "tarball"]);
    expect(form.get("tag")).toBe("beta");
    expect([...buildNpmForm("  ", tgz).keys()]).toEqual(["tarball"]);
  });

  it("uploads a tarball through a group", async () => {
    addNpmRepositories();
    const seen = captureUpload(uploaded);
    renderAt("/upload?repository=npm-group");
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Target repository")).toHaveValue("npm-group");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByText("Choose the package tarball")).toBeInTheDocument();
    await user.upload(screen.getByLabelText("Package tarball (.tgz)"), new File(["t"], "ui-1.2.0.tgz"));
    expect(screen.getByText("ui-1.2.0.tgz")).toBeInTheDocument();
    expect(screen.queryByText("Choose the package tarball")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Remove ui-1.2.0.tgz" }));
    await user.upload(screen.getByLabelText("Package tarball (.tgz)"), new File(["t"], "ui-1.2.0.tgz"));
    const tag = screen.getByLabelText("dist-tag");
    await user.clear(tag);
    await user.type(tag, "1.2.0");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByText(/must not look like a version/)).toBeInTheDocument();
    await user.clear(tag);
    await user.type(tag, "next");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByText("Uploaded 1 file to npm-hosted")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View component" })).toHaveAttribute(
      "href",
      "/search?q=%40company%2Fui",
    );
    expect(seen.repo).toBe("npm-group");
    expect(seen.form?.get("tag")).toBe("next");
    expect(seen.form?.get("tarball")).toBe("ui-1.2.0.tgz");
    expect(seen.order).toEqual(["tag", "tarball"]);
    expect(screen.queryByText("ui-1.2.0.tgz", { selector: "p" })).not.toBeInTheDocument();
  });
});
