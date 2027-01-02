import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { captureUpload } from "@/test/multipart";
import { renderAt } from "@/test/render";
import { asset } from "@/test/server";

import { buildMavenForm, guessFile, parsePom } from "./upload";

const uploaded = {
  repository: "maven-releases",
  assets: [
    asset("com/acme/lib/1.0.0/lib-1.0.0.jar", 1),
    asset("com/acme/lib/1.0.0/lib-1.0.0-sources.jar", 2),
  ],
};

async function fillCoordinates(user: ReturnType<typeof userEvent.setup>) {
  await user.type(await screen.findByLabelText("groupId"), "com.acme");
  await user.type(screen.getByLabelText("artifactId"), "lib");
  await user.type(screen.getByLabelText("version"), "1.0.0");
}

describe("maven upload form", () => {
  it("guesses classifiers and extensions from file names", () => {
    expect(guessFile("lib-1.0-sources.jar", "lib", "1.0")).toEqual({
      classifier: "sources",
      extension: "jar",
    });
    expect(guessFile("lib-1.0.pom", "lib", "1.0")).toEqual({ classifier: "", extension: "pom" });
    expect(guessFile("dist.tar.gz", "", "")).toEqual({ classifier: "", extension: "tar.gz" });
    expect(guessFile("README", "lib", "1.0")).toEqual({ classifier: "", extension: "" });
    expect(
      parsePom(
        "<project><parent><groupId>p.g</groupId><version>7</version></parent><artifactId>a</artifactId><packaging>war</packaging><dependencies><dependency><groupId>x</groupId><version>9</version></dependency></dependencies></project>",
      ),
    ).toEqual({ groupId: "p.g", artifactId: "a", version: "7", packaging: "war" });
    expect(parsePom("not xml")).toEqual({});
  });

  it("builds the multipart form", () => {
    const form = buildMavenForm(
      { groupId: " g ", artifactId: "a", version: "1", packaging: "", generatePom: false },
      [{ file: new File(["x"], "a-1.jar"), classifier: " ", extension: "jar" }],
    );
    expect(form.get("group_id")).toBe("g");
    expect(form.has("packaging")).toBe(false);
    expect(form.get("generate_pom")).toBe("false");
    expect(form.getAll("classifiers")).toEqual([""]);
    expect([...form.keys()]).toEqual([
      "group_id",
      "artifact_id",
      "version",
      "generate_pom",
      "classifiers",
      "extensions",
      "files",
    ]);
  });

  it("uploads files with detected classifiers and extensions", async () => {
    const seen = captureUpload(uploaded);
    renderAt("/upload?repository=maven-releases");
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
    expect(screen.getByRole("link", { name: "View package" })).toHaveAttribute("href", "/search?q=lib");
    expect(seen.repo).toBe("maven-releases");
    expect(seen.header).toBe("portal");
    expect(seen.form?.get("group_id")).toBe("com.acme");
    expect(seen.form?.get("generate_pom")).toBe("true");
    expect(seen.form?.getAll("classifiers")).toEqual(["", "sources"]);
    expect(seen.form?.getAll("extensions")).toEqual(["jar", "jar"]);
    expect(seen.form?.getAll("files")).toEqual(["lib-1.0.0.jar", "lib-1.0.0-sources.jar"]);
    expect(screen.queryByText("lib-1.0.0.jar", { selector: "p" })).not.toBeInTheDocument();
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
    const seen = captureUpload(uploaded, "version 1.0.0 already exists");
    renderAt("/upload?repository=maven-releases");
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
});
