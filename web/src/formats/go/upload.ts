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
