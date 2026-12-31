import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderAt } from "@/test/render";
import { db, err, http, HttpResponse, server } from "@/test/server";
import { asset } from "@/test/server";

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
