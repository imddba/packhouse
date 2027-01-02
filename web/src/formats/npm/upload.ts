export function buildNpmForm(tag: string, tarball: File): FormData {
  const form = new FormData();
  const trimmed = tag.trim();
  if (trimmed) form.append("tag", trimmed);
  form.append("tarball", tarball, tarball.name);
  return form;
}

export const npmDetection = {
  matches: async (file: File) => /\.tgz$/i.test(file.name),
};
