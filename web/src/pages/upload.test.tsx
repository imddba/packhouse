import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, http, HttpResponse, server } from "@/test/server";
import { zipWithEntry } from "@/test/zip";

const POM = `<project>
  <parent><groupId>com.parent</groupId><artifactId>parent</artifactId><version>9</version></parent>
  <groupId>com.acme</groupId>
  <artifactId>lib</artifactId>
  <version>1.0.0</version>
  <dependencies><dependency><groupId>x</groupId><artifactId>y</artifactId><version>2</version></dependency></dependencies>
</project>`;

function addNpmHosted() {
  const hosted = db.repositories.find((r) => r.name === "go-hosted")!;
  db.repositories.push({ ...hosted, name: "npm-hosted", format: "npm", allowed_names: [] });
}

function options(label: string) {
  return within(screen.getByLabelText(label))
    .getAllByRole("option")
    .map((o) => o.textContent);
}

describe("upload", () => {
  it("asks for files first and lists only formats with a portal upload form", async () => {
    db.repositories = [
      ...db.repositories,
      { ...db.repositories.find((r) => r.name === "go-hosted")!, name: "cargo-hosted", format: "cargo" },
    ];
    renderAt("/upload?repository=cargo-hosted");
    expect(await screen.findByRole("heading", { name: "Upload a package" })).toBeInTheDocument();
    expect(screen.getByText(/Choose files or a format/)).toBeInTheDocument();
    expect(screen.queryByLabelText("Target repository")).not.toBeInTheDocument();
    expect(options("Format")).toEqual(["Detect from files", "Maven", "Go"]);
    await userEvent.setup().selectOptions(screen.getByLabelText("Format"), "go");
    expect(options("Target repository")).toEqual(["go-hosted", "go-group → go-hosted"]);
  });

  it("detects Maven from the files, prefills the coordinates and explains a reused version", async () => {
    server.use(
      http.post("*/api/v1/repositories/:name/upload", () =>
        HttpResponse.json(
          {
            code: "conflict",
            message: "file already exists and the repository does not allow redeployment",
            reason: "version_exists",
            details: { version: "1.0.0", repository: "maven-releases" },
            request_id: "req-42",
          },
          { status: 409 },
        ),
      ),
    );
    renderAt("/upload");
    const user = userEvent.setup();
    await user.upload(await screen.findByLabelText("Select files to upload"), [
      new File([POM], "lib-1.0.0.pom"),
      new File(["jar"], "lib-1.0.0-sources.jar"),
    ]);
    expect(await screen.findByText("Detected format: Maven.")).toBeInTheDocument();
    expect(options("Target repository")).toEqual(["maven-releases", "maven-public → maven-releases"]);
    expect(screen.getByLabelText("groupId")).toHaveValue("com.acme");
    expect(screen.getByLabelText("artifactId")).toHaveValue("lib");
    expect(screen.getByLabelText("version")).toHaveValue("1.0.0");
    expect(screen.getByDisplayValue("sources")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Upload" }));
    const alert = await screen.findByText(
      "Version 1.0.0 was already published and version numbers cannot be reused. Publish a new version.",
    );
    const box = alert.closest("[role=alert]") as HTMLElement;
    expect(within(box).getByText("Details")).toBeInTheDocument();
    expect(within(box).getByText("req-42")).toBeInTheDocument();
    expect(within(box).getByText(/file already exists/)).toBeInTheDocument();
    expect(within(box).getByRole("button", { name: "Copy request ID" })).toBeInTheDocument();
  });

  it("detects npm tarballs and Go module zips", async () => {
    addNpmHosted();
    renderAt("/upload");
    const user = userEvent.setup();
    await user.upload(
      await screen.findByLabelText("Select files to upload"),
      new File(["t"], "ui-1.2.0.tgz"),
    );
    expect(await screen.findByText("Detected format: npm.")).toBeInTheDocument();
    expect(screen.getByText("ui-1.2.0.tgz", { selector: "p" })).toBeInTheDocument();
    expect(options("Target repository")).toEqual(["npm-hosted"]);
    const zip = new File([zipWithEntry("git.example.com/team/lib@v1.2.3/go.mod")], "source.zip");
    await user.upload(screen.getByLabelText("Select files to upload"), zip);
    expect(await screen.findByText("Detected format: Go.")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByLabelText("Module path")).toHaveValue("git.example.com/team/lib"));
    expect(screen.getByLabelText("Version")).toHaveValue("v1.2.3");
    expect(screen.getByText("source.zip", { selector: "p" })).toBeInTheDocument();
  });

  it("falls back to choosing the format by hand", async () => {
    addNpmHosted();
    renderAt("/upload");
    const user = userEvent.setup();
    const input = await screen.findByLabelText("Select files to upload");
    await user.upload(input, new File(["x"], "notes.txt"));
    expect(await screen.findByText(/could not be detected/)).toBeInTheDocument();
    await user.upload(input, [new File(["x"], "a.jar"), new File(["y"], "b.tgz")]);
    expect(await screen.findByText(/belong to different formats/)).toBeInTheDocument();
    expect(screen.queryByLabelText("Target repository")).not.toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Format"), "maven");
    expect(screen.getByLabelText("groupId")).toHaveValue("");
    expect(screen.queryByText(/belong to different formats/)).not.toBeInTheDocument();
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
