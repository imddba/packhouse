import { db } from "@/test/server";
import { zipWithEntry } from "@/test/zip";

import {
  GO_MODULE,
  GO_VERSION,
  goDownloadSnippet,
  goEnvSnippet,
  goGetSnippet,
  goPublishSnippet,
  internalPrefixes,
  modulePrefixes,
  netrcSnippet,
  parseGoModModule,
  parseZipPrefix,
  readZipPrefix,
  versionFromZipName,
} from "./module";

const repo = (name: string) => db.repositories.find((r) => r.name === name)!;

describe("gomod", () => {
  it("derives internal module prefixes", () => {
    expect(
      modulePrefixes(["a.com/x/*", "a.com/y/...", "a.com/z*", "a.com/w/**", " a.com/x/ ", "", "*"]),
    ).toEqual(["a.com/x", "a.com/y", "a.com/z", "a.com/w"]);
    expect(internalPrefixes(repo("go-hosted"), db.repositories)).toEqual([
      "git.example.com/team",
      "git.example.com/infra",
    ]);
    expect(internalPrefixes(repo("go-group"), db.repositories)).toEqual([
      "git.example.com/team",
      "git.example.com/infra",
    ]);
    expect(internalPrefixes(repo("go-group"), undefined)).toEqual([]);
    expect(internalPrefixes(repo("go-proxy"), db.repositories)).toEqual([]);
    expect(internalPrefixes({ ...repo("go-hosted"), allowed_names: undefined }, undefined)).toEqual([]);
  });

  it("builds client snippets", () => {
    expect(goEnvSnippet("http://h/repository/go-group/", ["a.com/x", "b.com"])).toBe(
      "go env -w GOPROXY=http://h/repository/go-group/\ngo env -w GONOSUMDB=a.com/x,b.com",
    );
    expect(goEnvSnippet("http://h/", [])).toContain("GONOSUMDB=git.example.com");
    expect(netrcSnippet("http://pkg.example.com:8080/repository/go-group/", "alice")).toBe(
      "machine pkg.example.com login alice password <token>",
    );
    expect(goPublishSnippet("http://h/repository/go-hosted/")).toBe(
      "PKG_TOKEN=<token> packhouse go-publish \\\n  --repository http://h/repository/go-hosted/ \\\n  --version v1.2.3 \\\n  --dir .",
    );
    expect(goDownloadSnippet("https://pkg.example.com/")).toBe(
      'curl -fLo packhouse "https://pkg.example.com/downloads/packhouse-$(go env GOOS)-$(go env GOARCH)"\nchmod +x packhouse',
    );
    expect(goGetSnippet("git.example.com/team/lib", "v1.2.3")).toBe("go get git.example.com/team/lib@v1.2.3");
  });

  it("validates module paths and versions", () => {
    expect(GO_VERSION.test("v1.2.3")).toBe(true);
    expect(GO_VERSION.test("v1.2.3-rc.1+build.5")).toBe(true);
    expect(GO_VERSION.test("1.2.3")).toBe(false);
    expect(GO_VERSION.test("v1.2")).toBe(false);
    expect(GO_MODULE.test("git.example.com/team/lib")).toBe(true);
    expect(GO_MODULE.test("git.example.com/team/")).toBe(false);
    expect(GO_MODULE.test("has space")).toBe(false);
  });

  it("reads module path and version from files", async () => {
    expect(parseGoModModule("module git.example.com/team/lib\n\ngo 1.24\n")).toBe("git.example.com/team/lib");
    expect(parseGoModModule('\n  module "example.com/quoted"\n')).toBe("example.com/quoted");
    expect(parseGoModModule("go 1.24\n")).toBe("");
    expect(versionFromZipName("lib@v1.2.3.zip")).toBe("v1.2.3");
    expect(versionFromZipName("v2.0.0-rc.1.zip")).toBe("v2.0.0-rc.1");
    expect(versionFromZipName("source.zip")).toBe("");
    const zip = zipWithEntry("git.example.com/team/lib@v1.2.3/go.mod");
    expect(parseZipPrefix(zip.buffer)).toEqual({
      module: "git.example.com/team/lib",
      version: "v1.2.3",
    });
    expect(await readZipPrefix(new Blob([zip]))).toEqual({
      module: "git.example.com/team/lib",
      version: "v1.2.3",
    });
    expect(parseZipPrefix(zipWithEntry("lib/go.mod").buffer)).toBeUndefined();
    expect(parseZipPrefix(new ArrayBuffer(40))).toBeUndefined();
    expect(parseZipPrefix(new ArrayBuffer(4))).toBeUndefined();
  });
});
