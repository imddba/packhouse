import { readFile } from "node:fs/promises";

import { test as base, expect, type APIRequestContext } from "@playwright/test";

import { baseURL, tokenFile } from "./env";
import { npmIntegrity, npmManifest, npmTarball, type NpmPackage } from "./tarball";

type Component = { id: number; name: string; repository: string };

export class Registry {
  constructor(readonly request: APIRequestContext) {}

  async publishNpm(pkg: NpmPackage, repository = "npm-hosted"): Promise<void> {
    const data = npmTarball(pkg);
    const attachment = `${pkg.name}-${pkg.version}.tgz`;
    const document = {
      _id: pkg.name,
      name: pkg.name,
      description: pkg.description,
      "dist-tags": { latest: pkg.version },
      versions: {
        [pkg.version]: {
          ...npmManifest(pkg),
          _id: `${pkg.name}@${pkg.version}`,
          dist: npmIntegrity(data),
        },
      },
      access: null,
      _attachments: {
        [attachment]: {
          content_type: "application/octet-stream",
          data: data.toString("base64"),
          length: data.length,
        },
      },
    };
    const res = await this.request.put(`/repository/${repository}/${pkg.name.replace("/", "%2f")}`, {
      headers: { "Content-Type": "application/json", "npm-command": "publish" },
      data: JSON.stringify(document),
    });
    expect(res.status(), await res.text()).toBe(201);
  }

  async findComponent(name: string): Promise<Component> {
    const res = await this.request.get("/api/v1/components", { params: { q: name, format: "npm" } });
    expect(res.status(), await res.text()).toBe(200);
    const page = (await res.json()) as { items: Component[] };
    const hit = page.items.find((c) => c.name === name);
    if (!hit) throw new Error(`component ${name} not found in ${JSON.stringify(page.items)}`);
    return hit;
  }
}

export async function adminToken(): Promise<string> {
  const saved = JSON.parse(await readFile(tokenFile, "utf8")) as { token: string };
  return saved.token;
}

export const test = base.extend<{ registry: Registry }>({
  registry: async ({ playwright }, provide) => {
    const request = await playwright.request.newContext({
      baseURL,
      extraHTTPHeaders: { Authorization: `Bearer ${await adminToken()}` },
    });
    await provide(new Registry(request));
    await request.dispose();
  },
});

export { expect };
