import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { captureUpload } from "@/test/multipart";
import { renderAt } from "@/test/render";
import { asset } from "@/test/server";
import { zipWithEntry } from "@/test/zip";

import { buildGoForm } from "./upload";

const uploaded = {
  repository: "go-hosted",
  assets: [
    asset("git.example.com/team/lib/@v/v1.2.3.mod", 1),
    asset("git.example.com/team/lib/@v/v1.2.3.zip", 2),
  ],
};

describe("go upload form", () => {
  it("builds the multipart form with the zip as the last part", () => {
    const zip = new File(["z"], "v1.0.0.zip");
    const form = buildGoForm({ module: " a.com/m ", version: "v1.0.0" }, { zip });
    expect(form.get("module")).toBe("a.com/m");
    expect(form.has("mod")).toBe(false);
    expect([...form.keys()]).toEqual(["module", "version", "zip"]);
    const withMod = buildGoForm(
      { module: "a.com/m", version: "v1.0.0" },
      { zip, mod: new File(["module a.com/m"], "go.mod") },
    );
    expect([...withMod.keys()]).toEqual(["module", "version", "mod", "zip"]);
  });

  it("uploads a Go module with module path and version read from the zip", async () => {
    const seen = captureUpload(uploaded);
    renderAt("/upload?repository=go-group");
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Target repository")).toHaveValue("go-group");
    expect(screen.queryByLabelText("groupId")).not.toBeInTheDocument();
    const zip = new File([zipWithEntry("git.example.com/team/lib@v1.2.3/go.mod")], "source.zip");
    await user.upload(screen.getByLabelText("Module zip"), zip);
    await waitFor(() => expect(screen.getByLabelText("Module path")).toHaveValue("git.example.com/team/lib"));
    expect(screen.getByLabelText("Version")).toHaveValue("v1.2.3");
    expect(screen.getByText("source.zip")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByText("Uploaded 2 files to go-hosted")).toBeInTheDocument();
    expect(screen.getByText("v1.2.3.zip")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View package" })).toHaveAttribute(
      "href",
      "/search?q=git.example.com%2Fteam%2Flib",
    );
    expect(seen.repo).toBe("go-group");
    expect(seen.header).toBe("portal");
    expect(seen.form?.get("module")).toBe("git.example.com/team/lib");
    expect(seen.form?.get("version")).toBe("v1.2.3");
    expect(seen.form?.get("zip")).toBe("source.zip");
    expect(seen.order).toEqual(["module", "version", "zip"]);
    expect(screen.queryByText("source.zip")).not.toBeInTheDocument();
  });

  it("switches to the Go form and takes the module path from go.mod", async () => {
    const seen = captureUpload(uploaded, "version v1.2.3 already exists");
    renderAt("/upload?repository=maven-releases");
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Target repository")).toHaveValue("maven-releases");
    await user.selectOptions(screen.getByLabelText("Format"), "go");
    const target = screen.getByLabelText("Target repository");
    await user.selectOptions(target, "go-hosted");
    await user.type(screen.getByLabelText("Module path"), "typed.example/x");
    await user.upload(
      screen.getByLabelText("go.mod (optional)"),
      new File(["module git.example.com/team/lib\n\ngo 1.24\n"], "go.mod"),
    );
    await waitFor(() => expect(screen.getByLabelText("Module path")).toHaveValue("git.example.com/team/lib"));
    await user.upload(screen.getByLabelText("Module zip"), new File(["not a zip"], "lib@v1.2.3.zip"));
    await waitFor(() => expect(screen.getByLabelText("Version")).toHaveValue("v1.2.3"));
    expect(screen.getByLabelText("Module path")).toHaveValue("git.example.com/team/lib");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("version v1.2.3 already exists");
    expect(seen.order).toEqual(["module", "version", "mod", "zip"]);
    expect(seen.form?.get("mod")).toBe("go.mod");
    await user.click(screen.getByRole("button", { name: "Remove go.mod" }));
    expect(screen.getByLabelText("go.mod (optional)")).toBeInTheDocument();
    expect(screen.getByText("Publish from the command line")).toBeInTheDocument();
    expect(screen.getByText(/packhouse go-publish \\/)).toHaveTextContent("/repository/go-hosted/");
    expect(screen.getByText(/curl -fLo packhouse/)).toBeInTheDocument();
  });

  it("validates Go module path, version and zip", async () => {
    renderAt("/upload?repository=go-hosted");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Module path"), "bad path/");
    await user.type(screen.getByLabelText("Version"), "1.2.3");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByText("Not a valid module path")).toBeInTheDocument();
    expect(screen.getByText("Use a semantic version starting with v, e.g. v1.2.3")).toBeInTheDocument();
    expect(screen.getByText("Choose the module zip")).toBeInTheDocument();
    await user.clear(screen.getByLabelText("Module path"));
    await user.type(screen.getByLabelText("Module path"), "git.example.com/team/lib");
    await user.clear(screen.getByLabelText("Version"));
    await user.type(screen.getByLabelText("Version"), "v1.2.3-rc.1");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    await waitFor(() => expect(screen.queryByText("Not a valid module path")).not.toBeInTheDocument());
    expect(screen.getByText("Choose the module zip")).toBeInTheDocument();
    await user.upload(screen.getByLabelText("Module zip"), new File(["z"], "v9.9.9.zip"));
    expect(screen.queryByText("Choose the module zip")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Version")).toHaveValue("v1.2.3-rc.1");
    await user.click(screen.getByRole("button", { name: "Remove v9.9.9.zip" }));
    expect(screen.getByLabelText("Module zip")).toBeInTheDocument();
  });
});
