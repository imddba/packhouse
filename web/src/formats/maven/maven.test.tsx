import { screen } from "@testing-library/react";

import { renderAt } from "@/test/render";
import { db } from "@/test/server";

import { maven } from ".";
import { policyKey, toSettings, toValues, versionPolicy } from "./settings";
import { dependencySnippet, distributionSnippet, settingsSnippet, splitCoordinates } from "./snippets";

const repo = (name: string) => db.repositories.find((r) => r.name === name)!;

describe("maven format", () => {
  it("builds client snippets", () => {
    expect(splitCoordinates("a.b:c")).toEqual({ groupId: "a.b", artifactId: "c" });
    expect(splitCoordinates("plain")).toEqual({ groupId: "", artifactId: "plain" });
    expect(settingsSnippet("http://x/")).toContain("<url>http://x/</url>");
    expect(distributionSnippet("http://x/", true)).toContain("<snapshotRepository>");
    expect(distributionSnippet("http://x/", false)).toContain("<repository>");
  });

  it("builds the dependency usage snippet", () => {
    const snippets = maven.usageSnippets?.("com.acme:lib", "1.0") ?? [];
    expect(snippets.map((s) => s.id)).toEqual(["maven", "gradle-kotlin", "gradle-groovy"]);
    expect(snippets[0]?.code).toBe(
      "<dependency>\n  <groupId>com.acme</groupId>\n  <artifactId>lib</artifactId>\n  <version>1.0</version>\n</dependency>",
    );
    expect(snippets[1]?.code).toBe('implementation("com.acme:lib:1.0")');
    expect(snippets[2]?.code).toBe("implementation 'com.acme:lib:1.0'");
    expect(dependencySnippet("plain", "2")).toContain("<groupId></groupId>");
  });

  it("round-trips repository settings", () => {
    expect(toValues(undefined)).toEqual({ versionPolicy: "release" });
    expect(toValues(repo("maven-snapshots").settings)).toEqual({ versionPolicy: "snapshot" });
    expect(toSettings({ versionPolicy: "mixed" }, "hosted")).toEqual({ maven: { version_policy: "mixed" } });
    expect(toSettings({ versionPolicy: "bogus" }, "hosted")).toEqual({
      maven: { version_policy: "release" },
    });
    expect(toSettings({ versionPolicy: "mixed" }, "proxy")).toBeUndefined();
    expect(toSettings({ versionPolicy: "mixed" }, "group")).toBeUndefined();
    const snapshots = repo("maven-snapshots");
    expect(toSettings(toValues(snapshots.settings), snapshots.type)).toEqual(snapshots.settings);
  });

  it("describes the version policy of hosted repositories", () => {
    expect(versionPolicy(repo("maven-releases"))).toBe("release");
    expect(policyKey(repo("maven-snapshots"))).toBe("maven:versionPolicy.snapshot");
    expect(policyKey(repo("maven-central"))).toBeUndefined();
    expect(policyKey({ ...repo("maven-releases"), settings: undefined })).toBeUndefined();
  });

  it("accepts portal uploads for release and mixed repositories only", () => {
    expect(maven.acceptsUpload?.(repo("maven-releases"))).toBe(true);
    expect(maven.acceptsUpload?.(repo("maven-snapshots"))).toBe(false);
  });

  it("shows a snapshot distribution snippet for snapshot repositories", async () => {
    renderAt("/repositories/maven-snapshots");
    expect(await screen.findByText(/<snapshotRepository>/)).toBeInTheDocument();
    expect(screen.getByText("Snapshot")).toBeInTheDocument();
    expect(screen.getByText("Add this to pom.xml and publish with mvn deploy.")).toBeInTheDocument();
    expect(screen.getByText(/PKG_TOKEN is a token/)).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Upload" })).toHaveLength(1);
  });

  it("shows the mirror snippet for proxy repositories", async () => {
    renderAt("/repositories/maven-central");
    expect(await screen.findByText(/<mirrorOf>\*<\/mirrorOf>/)).toBeInTheDocument();
    expect(
      screen.getByText("Add this to ~/.m2/settings.xml to resolve every dependency through this repository."),
    ).toBeInTheDocument();
  });

  it("shows the version policy field only for hosted repositories", async () => {
    renderAt("/admin/repositories/maven-snapshots/edit");
    expect(await screen.findByLabelText("Version policy")).toHaveValue("snapshot");
    expect(
      screen.getByText("One glob per line, e.g. com/company/*. Empty means unrestricted."),
    ).toBeInTheDocument();
  });
});
