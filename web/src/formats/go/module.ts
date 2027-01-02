import type { Repository } from "@/api/client";
import type { UsageSnippet } from "@/formats/types";

export const GO_VERSION = /^v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;
export const GO_MODULE = /^[A-Za-z0-9._~-]+(?:\/[A-Za-z0-9._~-]+)*$/;
export const PLACEHOLDER_PREFIX = "git.example.com";

const TRAILING_WILDCARD = /(?:\/?\*+|\/\.\.\.)$/;
const ZIP_LOCAL_HEADER = 0x04034b50;

export function modulePrefixes(patterns: string[]): string[] {
  const out = patterns
    .map((p) => p.trim().replace(TRAILING_WILDCARD, "").replace(/\/+$/, ""))
    .filter(Boolean);
  return [...new Set(out)];
}

export function internalPrefixes(repo: Repository, repos: Repository[] | undefined): string[] {
  if (repo.type === "hosted") return modulePrefixes(repo.allowed_names ?? []);
  if (repo.type !== "group") return [];
  const members = (repos ?? []).filter((r) => r.type === "hosted" && repo.members?.includes(r.name));
  return modulePrefixes(members.flatMap((r) => r.allowed_names ?? []));
}

export function goEnvSnippet(url: string, prefixes: string[]): string {
  const nosumdb = prefixes.length ? prefixes.join(",") : PLACEHOLDER_PREFIX;
  return `go env -w GOPROXY=${url}
go env -w GONOSUMDB=${nosumdb}`;
}

export function netrcSnippet(url: string, username: string): string {
  return `machine ${new URL(url).hostname} login ${username} password <token>`;
}

export function goPublishSnippet(url: string): string {
  return `PKG_TOKEN=<token> packhouse go-publish \\
  --repository ${url} \\
  --version v1.2.3 \\
  --dir .`;
}

export function goDownloadSnippet(baseUrl: string): string {
  return `curl -fLo packhouse "${baseUrl.replace(/\/+$/, "")}/downloads/packhouse-$(go env GOOS)-$(go env GOARCH)"
chmod +x packhouse`;
}

export function goCurlPublishSnippet(url: string, module: string): string {
  const base = `${url.replace(/\/?$/, "/")}${escapeModulePath(module)}/@v/v1.2.3`;
  return `curl -fsS -H "Authorization: Bearer $PKG_TOKEN" -T go.mod "${base}.mod"
curl -fsS -H "Authorization: Bearer $PKG_TOKEN" -T module.zip "${base}.zip"`;
}

function escapeModulePath(module: string): string {
  return module.replace(/[A-Z]/g, (c) => `!${c.toLowerCase()}`);
}

export function goGetSnippet(module: string, version: string): string {
  return `go get ${module}@${version}`;
}

export function usageSnippets(module: string, version: string): UsageSnippet[] {
  return [{ id: "go-get", labelKey: "go:usage.goGet", code: goGetSnippet(module, version) }];
}

export function parseGoModModule(content: string): string {
  const m = /^\s*module\s+("?)([^\s"]+)\1/m.exec(content);
  return m?.[2] ?? "";
}

export function versionFromZipName(name: string): string {
  const m = /(?:^|@)(v\d+\.\d+\.\d+[^@/]*)\.zip$/.exec(name);
  return m?.[1] ?? "";
}

export function parseZipPrefix(buf: ArrayBuffer): { module: string; version: string } | undefined {
  if (buf.byteLength < 30) return undefined;
  const view = new DataView(buf);
  if (view.getUint32(0, true) !== ZIP_LOCAL_HEADER) return undefined;
  const length = view.getUint16(26, true);
  const name = new TextDecoder().decode(new Uint8Array(buf, 30, Math.min(length, buf.byteLength - 30)));
  const m = /^(.+?)@(v[^/]+)\//.exec(name);
  return m ? { module: m[1] as string, version: m[2] as string } : undefined;
}

export async function readZipPrefix(file: Blob): Promise<{ module: string; version: string } | undefined> {
  return parseZipPrefix(await file.slice(0, 4096).arrayBuffer());
}
