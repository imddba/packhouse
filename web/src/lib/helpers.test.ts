import { ApiError, toApiError, unwrap } from "@/api/client";
import { errorText } from "@/components/error-message";
import { splitList } from "@/features/admin";
import { isChecksum } from "@/features/components";

import { fileName, formatBytes, formatDate } from "./utils";

describe("helpers", () => {
  it("formats sizes and dates", () => {
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1536)).toBe("1.5 KiB");
    expect(formatBytes(20 * 1024 * 1024)).toBe("20 MiB");
    expect(formatBytes(5 * 1024 ** 5)).toBe("5120 TiB");
    expect(formatDate(undefined, "en")).toBe("-");
    expect(formatDate("2026-12-31T10:00:00Z", "en")).toMatch(/2026/);
  });

  it("parses lists, checksums and file names", () => {
    expect(splitList("a, b  c,,")).toEqual(["a", "b", "c"]);
    expect(isChecksum("a".repeat(40))).toBe(true);
    expect(isChecksum("demo")).toBe(false);
    expect(fileName("a/b/c.jar")).toBe("c.jar");
  });

  it("maps API errors", async () => {
    const t = ((key: string, opts?: { defaultValue?: string }) =>
      key === "apiErrors.codes.forbidden"
        ? "No"
        : key === "apiErrors.unknown"
          ? "Failed"
          : (opts?.defaultValue ?? key)) as never;
    expect(errorText(t, new ApiError(403, "forbidden", "x"))).toBe("No");
    expect(errorText(t, new ApiError(409, "conflict", "exists"))).toBe("Failed");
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
