import { parseGoModModule, readZipPrefix, versionFromZipName } from "./module";

export type GoModuleFields = { module: string; version: string };

export type GoModuleFiles = { zip: File; mod?: File };

export function buildGoForm(fields: GoModuleFields, files: GoModuleFiles): FormData {
  const form = new FormData();
  form.append("module", fields.module.trim());
  form.append("version", fields.version.trim());
  if (files.mod) form.append("mod", files.mod, files.mod.name);
  form.append("zip", files.zip, files.zip.name);
  return form;
}

export const goDetection = {
  matches: async (file: File) =>
    /\.mod$/i.test(file.name) || (/\.zip$/i.test(file.name) && !!(await readZipPrefix(file))),
  prefill: async (files: File[]) => {
    const out: Record<string, string> = {};
    const zip = files.find((f) => /\.zip$/i.test(f.name));
    const mod = files.find((f) => /\.mod$/i.test(f.name));
    const found = zip ? await readZipPrefix(zip) : undefined;
    const module = (mod ? parseGoModModule(await mod.text()) : "") || found?.module || "";
    const version = found?.version || (zip ? versionFromZipName(zip.name) : "");
    if (module) out.module = module;
    if (version) out.version = version;
    return out;
  },
};
