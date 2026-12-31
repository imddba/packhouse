import { CLIENT_HEADER, toApiError, type UploadResult } from "@/api/client";

export type UploadFile = { file: File; classifier: string; extension: string };

export type UploadFields = {
  groupId: string;
  artifactId: string;
  version: string;
  packaging: string;
  generatePom: boolean;
};

const COMPOUND = [".tar.gz", ".tar.bz2", ".tar.xz"];

export function guessFile(
  name: string,
  artifactId: string,
  version: string,
): { classifier: string; extension: string } {
  const compound = COMPOUND.find((c) => name.endsWith(c));
  const dot = name.lastIndexOf(".");
  const extension = compound ? compound.slice(1) : dot > 0 ? name.slice(dot + 1) : "";
  const base = name.slice(0, name.length - (extension ? extension.length + 1 : 0));
  const prefix = artifactId && version ? `${artifactId}-${version}` : "";
  const classifier = prefix && base.startsWith(`${prefix}-`) ? base.slice(prefix.length + 1) : "";
  return { classifier, extension };
}

export function buildUploadForm(fields: UploadFields, files: UploadFile[]): FormData {
  const form = new FormData();
  form.append("group_id", fields.groupId.trim());
  form.append("artifact_id", fields.artifactId.trim());
  form.append("version", fields.version.trim());
  if (fields.packaging.trim()) form.append("packaging", fields.packaging.trim());
  form.append("generate_pom", String(fields.generatePom));
  for (const f of files) form.append("classifiers", f.classifier.trim());
  for (const f of files) form.append("extensions", f.extension.trim());
  for (const f of files) form.append("files", f.file, f.file.name);
  return form;
}

export type GoUploadFields = { module: string; version: string };

export type GoUploadFiles = { zip: File; mod?: File };

export function buildGoUploadForm(fields: GoUploadFields, files: GoUploadFiles): FormData {
  const form = new FormData();
  form.append("module", fields.module.trim());
  form.append("version", fields.version.trim());
  if (files.mod) form.append("mod", files.mod, files.mod.name);
  form.append("zip", files.zip, files.zip.name);
  return form;
}

function postUpload(
  url: string,
  body: FormData,
  onProgress?: (fraction: number) => void,
): Promise<UploadResult> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", url);
    xhr.setRequestHeader(CLIENT_HEADER, "portal");
    xhr.responseType = "json";
    xhr.upload.addEventListener("progress", (e) => {
      if (e.lengthComputable) onProgress?.(e.loaded / e.total);
    });
    xhr.addEventListener("load", () => {
      if (xhr.status === 201) resolve(xhr.response as UploadResult);
      else reject(toApiError(xhr.status, xhr.response));
    });
    xhr.addEventListener("error", () => reject(new Error("network error")));
    xhr.send(body);
  });
}

function uploadUrl(repository: string, format: string): string {
  return `/api/v1/repositories/${encodeURIComponent(repository)}/${format}/upload`;
}

export function uploadMaven(
  repository: string,
  fields: UploadFields,
  files: UploadFile[],
  onProgress?: (fraction: number) => void,
): Promise<UploadResult> {
  return postUpload(uploadUrl(repository, "maven"), buildUploadForm(fields, files), onProgress);
}

export function uploadGo(
  repository: string,
  fields: GoUploadFields,
  files: GoUploadFiles,
  onProgress?: (fraction: number) => void,
): Promise<UploadResult> {
  return postUpload(uploadUrl(repository, "go"), buildGoUploadForm(fields, files), onProgress);
}
