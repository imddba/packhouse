import type { Repository } from "@/api/client";

import { genericFormat } from "./generic";
import { go } from "./go";
import { maven } from "./maven";
import { npm } from "./npm";
import type { FormatDescriptor, FormatSettings, SettingsValues } from "./types";

export const formats = { maven, go, npm } satisfies Record<string, FormatDescriptor>;

export type Format = keyof typeof formats;

export const defaultFormat: Format = "maven";

function isKnown(name: string): name is Format {
  return Object.hasOwn(formats, name);
}

export function formatOf(name: string | undefined): FormatDescriptor {
  if (name && isKnown(name)) return formats[name];
  return genericFormat(name ?? "");
}

export function formatNames(reported: string[] | undefined): string[] {
  return reported?.length ? reported : Object.keys(formats);
}

export function namespaceFormats(): FormatDescriptor[] {
  return Object.values(formats).filter((f: FormatDescriptor) => !!f.namespace);
}

function canUpload(r: Repository): boolean {
  const format = formatOf(r.format);
  if (!r.can_write || !format.UploadForm) return false;
  if (r.type === "group") return !!r.write_member;
  if (r.type !== "hosted" || r.write_policy === "read_only") return false;
  return format.acceptsUpload?.(r) ?? true;
}

export function uploadTargets(repos: Repository[] | undefined): Repository[] {
  return (repos ?? []).filter(canUpload);
}

export function settingsValues(settings: FormatSettings | undefined): Record<string, SettingsValues> {
  return Object.fromEntries(
    Object.values(formats).flatMap((f: FormatDescriptor) =>
      f.settings ? [[f.name, f.settings.toValues(settings)]] : [],
    ),
  );
}
