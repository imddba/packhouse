import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, err, http, HttpResponse, server } from "@/test/server";
import { asset } from "@/test/server";
import { zipWithEntry } from "@/test/zip";

type Parts = { get(name: string): string | undefined; getAll(name: string): string[] };

function parseMultipart(body: string, contentType: string): Parts {
  const boundary = contentType.split("boundary=")[1] ?? "";
  const parts = body
    .split(`--${boundary}`)
    .slice(1, -1)
    .map((chunk) => {
      const [head = "", ...rest] = chunk.replace(/^\r\n/, "").split("\r\n\r\n");
      const name = /name="([^"]*)"/.exec(head)?.[1] ?? "";
      const filename = /filename="([^"]*)"/.exec(head)?.[1];
      return { name, value: filename ?? rest.join("\r\n\r\n").replace(/\r\n$/, "") };
    });
  return {
    get: (name) => parts.find((p) => p.name === name)?.value,
    getAll: (name) => parts.filter((p) => p.name === name).map((p) => p.value),
  };
}

function captureUpload(status = 201) {
  const seen: { repo?: string; form?: Parts; header?: string | null } = {};
  server.use(
    http.post("*/api/v1/repositories/:name/maven/upload", async ({ request, params }) => {
      seen.repo = String(params.name);
      seen.header = request.headers.get("X-Pkg-Client");
      seen.form = parseMultipart(await request.text(), request.headers.get("content-type") ?? "");
      if (status !== 201) return err(status, "conflict", "version 1.0.0 already exists");
      return HttpResponse.json(
        {
          repository: "maven-releases",
          assets: [
            asset("com/acme/lib/1.0.0/lib-1.0.0.jar", 1),
            asset("com/acme/lib/1.0.0/lib-1.0.0-sources.jar", 2),
          ],
        },
        { status: 201 },
      );
    }),
  );
  return seen;
}

async function fillCoordinates(user: ReturnType<typeof userEvent.setup>) {
  await user.type(await screen.findByLabelText("groupId"), "com.acme");
  await user.type(screen.getByLabelText("artifactId"), "lib");
  await user.type(screen.getByLabelText("version"), "1.0.0");
}

function captureGoUpload(status = 201) {
  const seen: { repo?: string; form?: Parts; header?: string | null; order?: string[] } = {};
  server.use(
    http.post("*/api/v1/repositories/:name/go/upload", async ({ request, params }) => {
      seen.repo = String(params.name);
      seen.header = request.headers.get("X-Pkg-Client");
      const body = await request.text();
      seen.form = parseMultipart(body, request.headers.get("content-type") ?? "");
      seen.order = [...body.matchAll(/\bname="([^"]*)"/g)].map((m) => m[1] ?? "");
      if (status !== 201) return err(status, "conflict", "version v1.2.3 already exists");
      return HttpResponse.json(
        {
          repository: "go-hosted",
          assets: [
            asset("git.example.com/team/lib/@v/v1.2.3.mod", 1),
            asset("git.example.com/team/lib/@v/v1.2.3.zip", 2),
          ],
        },
        { status: 201 },
      );
    }),
  );
  return seen;
}

describe("upload", () => {
  it("uploads files with detected classifiers and extensions", async () => {
    const seen = captureUpload();
    renderAt("/upload");
    const user = userEvent.setup();
    await fillCoordinates(user);
    const files = [
      new File(["main"], "lib-1.0.0.jar"),
      new File(["src"], "lib-1.0.0-sources.jar"),
      new File(["x"], "notes.tar.gz"),
    ];
    await user.upload(screen.getByLabelText("Choose files"), files);
    expect(screen.getByDisplayValue("sources")).toBeInTheDocument();
    expect(screen.getByDisplayValue("tar.gz")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Remove notes.tar.gz" }));
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByText("Uploaded 2 files to maven-releases")).toBeInTheDocument();
    expect(seen.repo).toBe("maven-releases");
    expect(seen.header).toBe("portal");
    expect(seen.form?.get("group_id")).toBe("com.acme");
    expect(seen.form?.get("generate_pom")).toBe("true");
    expect(seen.form?.getAll("classifiers")).toEqual(["", "sources"]);
    expect(seen.form?.getAll("extensions")).toEqual(["jar", "jar"]);
    expect(seen.form?.getAll("files")).toEqual(["lib-1.0.0.jar", "lib-1.0.0-sources.jar"]);
  });

  it("validates coordinates, snapshot versions and missing files", async () => {
    renderAt("/upload?repository=maven-public");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("groupId"), "bad group");
    await user.type(screen.getByLabelText("artifactId"), "lib");
    await user.type(screen.getByLabelText("version"), "1.0-SNAPSHOT");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(
      await screen.findByText("Only letters, digits, dots, underscores and hyphens"),
    ).toBeInTheDocument();
    expect(screen.getByText("Snapshot versions cannot be uploaded from the portal")).toBeInTheDocument();
    expect(screen.getByText("Choose at least one file")).toBeInTheDocument();
    expect(screen.getByLabelText("Target repository")).toHaveValue("maven-public");
  });

  it("disables POM generation when a POM is uploaded and shows server errors", async () => {
    const seen = captureUpload(409);
    renderAt("/upload");
    const user = userEvent.setup();
    await fillCoordinates(user);
    await user.upload(screen.getByLabelText("Choose files"), [new File(["<project/>"], "lib-1.0.0.pom")]);
    expect(screen.getByText("A POM file is included")).toBeInTheDocument();
    const classifier = screen.getByLabelText("classifier");
    await user.type(classifier, "x");
    await user.clear(classifier);
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("version 1.0.0 already exists");
    expect(seen.form?.get("generate_pom")).toBe("false");
  });

  it("uploads a Go module with module path and version read from the zip", async () => {
    const seen = captureGoUpload();
    renderAt("/upload?repository=go-group");
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Target repository")).toHaveValue("go-group");
    expect(screen.queryByLabelText("groupId")).not.toBeInTheDocument();
    const zip = new File([zipWithEntry("git.example.com/team/lib@v1.2.3/go.mod")], "source.zip");
    await user.upload(screen.getByLabelText("Module zip"), zip);
    await waitFor(() => expect(screen.getByLabelText("Module path")).toHaveValue("git.example.com/team/lib"));
    expect(screen.getByLabelText("version")).toHaveValue("v1.2.3");
    expect(screen.getByText("source.zip")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByText("Uploaded 2 files to go-hosted")).toBeInTheDocument();
    expect(screen.getByText("v1.2.3.zip")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View component" })).toHaveAttribute(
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
    const seen = captureGoUpload(409);
    renderAt("/upload");
    const user = userEvent.setup();
    const target = await screen.findByLabelText("Target repository");
    expect(target).toHaveValue("maven-releases");
    await user.selectOptions(target, "go-hosted");
    await user.type(screen.getByLabelText("Module path"), "typed.example/x");
    await user.upload(
      screen.getByLabelText("go.mod (optional)"),
      new File(["module git.example.com/team/lib\n\ngo 1.24\n"], "go.mod"),
    );
    await waitFor(() => expect(screen.getByLabelText("Module path")).toHaveValue("git.example.com/team/lib"));
    await user.upload(screen.getByLabelText("Module zip"), new File(["not a zip"], "lib@v1.2.3.zip"));
    await waitFor(() => expect(screen.getByLabelText("version")).toHaveValue("v1.2.3"));
    expect(screen.getByLabelText("Module path")).toHaveValue("git.example.com/team/lib");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("version v1.2.3 already exists");
    expect(seen.order).toEqual(["module", "version", "mod", "zip"]);
    expect(seen.form?.get("mod")).toBe("go.mod");
    await user.click(screen.getByRole("button", { name: "Remove go.mod" }));
    expect(screen.getByLabelText("go.mod (optional)")).toBeInTheDocument();
  });

  it("validates Go module path, version and zip", async () => {
    renderAt("/upload?repository=go-hosted");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Module path"), "bad path/");
    await user.type(screen.getByLabelText("version"), "1.2.3");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(await screen.findByText("Not a valid module path")).toBeInTheDocument();
    expect(screen.getByText("Use a semantic version starting with v, e.g. v1.2.3")).toBeInTheDocument();
    expect(screen.getByText("Choose the module zip")).toBeInTheDocument();
    await user.clear(screen.getByLabelText("Module path"));
    await user.type(screen.getByLabelText("Module path"), "git.example.com/team/lib");
    await user.clear(screen.getByLabelText("version"));
    await user.type(screen.getByLabelText("version"), "v1.2.3-rc.1");
    await user.click(screen.getByRole("button", { name: "Upload" }));
    await waitFor(() => expect(screen.queryByText("Not a valid module path")).not.toBeInTheDocument());
    expect(screen.getByText("Choose the module zip")).toBeInTheDocument();
    await user.upload(screen.getByLabelText("Module zip"), new File(["z"], "v9.9.9.zip"));
    expect(screen.queryByText("Choose the module zip")).not.toBeInTheDocument();
    expect(screen.getByLabelText("version")).toHaveValue("v1.2.3-rc.1");
    await user.click(screen.getByRole("button", { name: "Remove v9.9.9.zip" }));
    expect(screen.getByLabelText("Module zip")).toBeInTheDocument();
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
