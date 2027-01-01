import type { Schemas } from "@/api/client";

import { err, http, HttpResponse, server } from "./server";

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

export function captureUpload(result: Schemas["UploadResult"], conflict?: string) {
  const seen: { repo?: string; form?: Parts; header?: string | null; order?: string[] } = {};
  server.use(
    http.post("*/api/v1/repositories/:name/upload", async ({ request, params }) => {
      seen.repo = String(params.name);
      seen.header = request.headers.get("X-Pkg-Client");
      const body = await request.text();
      seen.form = parseMultipart(body, request.headers.get("content-type") ?? "");
      seen.order = [...body.matchAll(/\bname="([^"]*)"/g)].map((m) => m[1] ?? "");
      if (conflict) return err(409, "conflict", conflict);
      return HttpResponse.json(result, { status: 201 });
    }),
  );
  return seen;
}
