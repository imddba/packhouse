export type MavenFile = { file: File; classifier: string; extension: string };

export type MavenCoordinates = {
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

export function buildMavenForm(fields: MavenCoordinates, files: MavenFile[]): FormData {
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
