import type { UsageSnippet } from "@/formats/types";

export const NPM_TAG = /^(?!v?\d+\.\d+\.\d+)[^\s/%\\]{1,128}$/;

export function registryKey(url: string): string {
  try {
    const u = new URL(url);
    return `//${u.host}${u.pathname.endsWith("/") ? u.pathname : `${u.pathname}/`}`;
  } catch {
    return url.replace(/^[a-z]+:/i, "");
  }
}

export function authTokenLine(url: string): string {
  return `${registryKey(url)}:_authToken=\${PKG_TOKEN}`;
}

export function npmrcSnippet(url: string, scope?: string): string {
  const registry = scope ? `${scope}:registry=${url}` : `registry=${url}`;
  return `${registry}\n${authTokenLine(url)}`;
}

export function publishConfigSnippet(url: string, name = "@company/ui"): string {
  return `{
  "name": "${name}",
  "version": "1.0.0",
  "publishConfig": {
    "registry": "${url}"
  }
}`;
}

export function installSnippet(name: string, version: string): string {
  return `npm install ${name}@${version}`;
}

export function usageSnippets(name: string, version: string): UsageSnippet[] {
  return [
    { id: "npm", labelKey: "npm:usage.npm", code: installSnippet(name, version) },
    { id: "pnpm", labelKey: "npm:usage.pnpm", code: `pnpm add ${name}@${version}` },
    { id: "yarn", labelKey: "npm:usage.yarn", code: `yarn add ${name}@${version}` },
  ];
}

export function packageOfPath(path: string | undefined): string {
  if (!path) return "";
  const i = path.indexOf("/-/");
  return i < 0 ? "" : path.slice(0, i);
}
