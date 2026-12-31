export function splitCoordinates(name: string): { groupId: string; artifactId: string } {
  const i = name.lastIndexOf(":");
  if (i < 0) return { groupId: "", artifactId: name };
  return { groupId: name.slice(0, i), artifactId: name.slice(i + 1) };
}

export function settingsSnippet(url: string, serverId = "packhouse"): string {
  return `<settings>
  <servers>
    <server>
      <id>${serverId}</id>
      <username>token</username>
      <password>\${env.PKG_TOKEN}</password>
    </server>
  </servers>
  <mirrors>
    <mirror>
      <id>${serverId}</id>
      <mirrorOf>*</mirrorOf>
      <url>${url}</url>
    </mirror>
  </mirrors>
</settings>`;
}

export function distributionSnippet(url: string, snapshot: boolean, serverId = "packhouse"): string {
  const tag = snapshot ? "snapshotRepository" : "repository";
  return `<distributionManagement>
  <${tag}>
    <id>${serverId}</id>
    <url>${url}</url>
  </${tag}>
</distributionManagement>`;
}

export function dependencySnippet(groupId: string, artifactId: string, version: string): string {
  return `<dependency>
  <groupId>${groupId}</groupId>
  <artifactId>${artifactId}</artifactId>
  <version>${version}</version>
</dependency>`;
}

const CHECKSUM = /^(?:[0-9a-f]{32}|[0-9a-f]{40}|[0-9a-f]{64}|[0-9a-f]{128})$/i;

export function isChecksum(q: string): boolean {
  return CHECKSUM.test(q.trim());
}

export function fileName(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}
