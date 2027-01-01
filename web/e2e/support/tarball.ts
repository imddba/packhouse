import { createHash } from "node:crypto";
import { gzipSync } from "node:zlib";

const BLOCK = 512;
const MTIME = 499162500;

type Entry = { name: string; body: string };

function octal(value: number, width: number): string {
  return `${value.toString(8).padStart(width - 1, "0")}\0`;
}

function header(name: string, size: number): Buffer {
  const h = Buffer.alloc(BLOCK);
  h.write(name, 0, 100, "utf8");
  h.write(octal(0o644, 8), 100, "ascii");
  h.write(octal(0, 8), 108, "ascii");
  h.write(octal(0, 8), 116, "ascii");
  h.write(octal(size, 12), 124, "ascii");
  h.write(octal(MTIME, 12), 136, "ascii");
  h.fill(" ", 148, 156);
  h.write("0", 156, "ascii");
  h.write("ustar\0", 257, "ascii");
  h.write("00", 263, "ascii");
  const sum = h.reduce((acc, byte) => acc + byte, 0);
  h.write(`${octal(sum, 7)} `, 148, "ascii");
  return h;
}

export function tgz(entries: Entry[]): Buffer {
  const parts: Buffer[] = [];
  for (const entry of entries) {
    const body = Buffer.from(entry.body, "utf8");
    parts.push(header(entry.name, body.length), body, Buffer.alloc((BLOCK - (body.length % BLOCK)) % BLOCK));
  }
  parts.push(Buffer.alloc(BLOCK * 2));
  return gzipSync(Buffer.concat(parts));
}

export type NpmPackage = { name: string; version: string; description: string; readme?: string };

export function npmManifest(pkg: NpmPackage): Record<string, unknown> {
  return {
    name: pkg.name,
    version: pkg.version,
    description: pkg.description,
    main: "index.js",
    license: "MIT",
  };
}

export function npmTarball(pkg: NpmPackage): Buffer {
  const entries: Entry[] = [
    { name: "package/package.json", body: `${JSON.stringify(npmManifest(pkg), null, 2)}\n` },
    { name: "package/index.js", body: "module.exports = {};\n" },
  ];
  if (pkg.readme !== undefined) entries.push({ name: "package/README.md", body: pkg.readme });
  return tgz(entries);
}

export function npmIntegrity(data: Buffer): { shasum: string; integrity: string } {
  return {
    shasum: createHash("sha1").update(data).digest("hex"),
    integrity: `sha512-${createHash("sha512").update(data).digest("base64")}`,
  };
}
