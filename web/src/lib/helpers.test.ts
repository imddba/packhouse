import { ApiError, toApiError, unwrap } from "@/api/client";
import { errorText } from "@/components/error-message";
import { splitList } from "@/features/admin";
import {
  dependencySnippet,
  distributionSnippet,
  fileName,
  isChecksum,
  settingsSnippet,
  splitCoordinates,
} from "@/features/maven";
import { uploadTargets } from "@/features/repositories";
import { buildGoUploadForm, buildUploadForm, guessFile } from "@/features/upload";
import en from "@/locales/en.json";
import zh from "@/locales/zh-CN.json";
import { db } from "@/test/server";

import { formatBytes, formatDate } from "./utils";

function keys(o: object, prefix = ""): string[] {
  return Object.entries(o).flatMap(([k, v]) =>
    v && typeof v === "object" ? keys(v as object, `${prefix}${k}.`) : [`${prefix}${k}`],
  );
}

describe("helpers", () => {
  it("keeps both locales in sync", () => {
    expect(keys(zh).sort()).toEqual(keys(en).sort());
  });

  it("formats sizes and dates", () => {
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1536)).toBe("1.5 KiB");
    expect(formatBytes(20 * 1024 * 1024)).toBe("20 MiB");
    expect(formatBytes(5 * 1024 ** 5)).toBe("5120 TiB");
    expect(formatDate(undefined, "en")).toBe("-");
    expect(formatDate("2026-12-31T10:00:00Z", "en")).toMatch(/2026/);
  });

  it("builds maven snippets", () => {
    expect(splitCoordinates("a.b:c")).toEqual({ groupId: "a.b", artifactId: "c" });
    expect(splitCoordinates("plain")).toEqual({ groupId: "", artifactId: "plain" });
    expect(settingsSnippet("http://x/")).toContain("<url>http://x/</url>");
    expect(distributionSnippet("http://x/", true)).toContain("<snapshotRepository>");
    expect(dependencySnippet("g", "a", "1")).toContain("<version>1</version>");
    expect(isChecksum("a".repeat(40))).toBe(true);
    expect(isChecksum("demo")).toBe(false);
    expect(fileName("a/b/c.jar")).toBe("c.jar");
  });

  it("guesses classifiers and builds upload forms", () => {
    expect(guessFile("lib-1.0-sources.jar", "lib", "1.0")).toEqual({
      classifier: "sources",
      extension: "jar",
    });
    expect(guessFile("lib-1.0.pom", "lib", "1.0")).toEqual({ classifier: "", extension: "pom" });
    expect(guessFile("dist.tar.gz", "", "")).toEqual({ classifier: "", extension: "tar.gz" });
    expect(guessFile("README", "lib", "1.0")).toEqual({ classifier: "", extension: "" });
    const form = buildUploadForm(
      { groupId: " g ", artifactId: "a", version: "1", packaging: "", generatePom: false },
      [{ file: new File(["x"], "a-1.jar"), classifier: "", extension: "jar" }],
    );
    expect(form.get("group_id")).toBe("g");
    expect(form.has("packaging")).toBe(false);
    expect(splitList("a, b  c,,")).toEqual(["a", "b", "c"]);
    const zip = new File(["z"], "v1.0.0.zip");
    const goForm = buildGoUploadForm({ module: " a.com/m ", version: "v1.0.0" }, { zip });
    expect(goForm.get("module")).toBe("a.com/m");
    expect(goForm.has("mod")).toBe(false);
    expect([...goForm.keys()]).toEqual(["module", "version", "zip"]);
    const withMod = buildGoUploadForm(
      { module: "a.com/m", version: "v1.0.0" },
      { zip, mod: new File(["module a.com/m"], "go.mod") },
    );
    expect([...withMod.keys()]).toEqual(["module", "version", "mod", "zip"]);
  });

  it("selects upload targets", () => {
    expect(uploadTargets(db.repositories).map((r) => r.name)).toEqual([
      "maven-releases",
      "maven-public",
      "go-hosted",
      "go-group",
    ]);
    const goHosted = db.repositories.find((r) => r.name === "go-hosted")!;
    expect(uploadTargets([{ ...goHosted, write_policy: "read_only" }])).toEqual([]);
    expect(uploadTargets([{ ...goHosted, format: "npm" }])).toEqual([]);
    expect(uploadTargets([{ ...goHosted, can_write: false }])).toEqual([]);
    expect(uploadTargets(undefined)).toEqual([]);
  });

  it("maps API errors", async () => {
    const t = ((key: string, opts?: { defaultValue?: string }) =>
      key === "errors.forbidden" ? "No" : (opts?.defaultValue ?? key)) as never;
    expect(errorText(t, new ApiError(403, "forbidden", "x"))).toBe("No");
    expect(errorText(t, new ApiError(409, "conflict", "exists"))).toBe("exists");
    expect(errorText(t, new ApiError(500, "internal", "boom"))).toBe("boom");
    expect(errorText(t, new Error("plain"))).toBe("plain");
    expect(errorText(t, "text")).toBe("text");
    expect(toApiError(502, null).code).toBe("internal");
    expect(toApiError(400, "nope").code).toBe("invalid_argument");
    await expect(
      unwrap(
        Promise.resolve({
          error: { code: "forbidden", message: "m", request_id: "r" },
          response: new Response(null, { status: 403 }),
        }),
      ),
    ).rejects.toMatchObject({ code: "forbidden", requestId: "r" });
  });
});
