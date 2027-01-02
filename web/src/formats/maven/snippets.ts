import type { UsageSnippet } from "@/formats/types";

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
  return snapshot ? deploySnippet(undefined, url, serverId) : deploySnippet(url, undefined, serverId);
}

export function deploySnippet(
  release: string | undefined,
  snapshot: string | undefined,
  serverId = "packhouse",
): string {
  const entry = (tag: string, url: string) => `  <${tag}>
    <id>${serverId}</id>
    <url>${url}</url>
  </${tag}>`;
  const entries = [
    release ? entry("repository", release) : "",
    snapshot ? entry("snapshotRepository", snapshot) : "",
  ].filter(Boolean);
  return `<distributionManagement>
${entries.join("\n")}
</distributionManagement>`;
}

export function gradleRepositorySnippet(url: string): string {
  return `repositories {
    maven {
        url = uri("${url}")
        credentials {
            username = "token"
            password = System.getenv("PKG_TOKEN")
        }
    }
}`;
}

export function gradleKotlinSnippet(name: string, version: string): string {
  return `implementation("${name}:${version}")`;
}

export function gradleGroovySnippet(name: string, version: string): string {
  return `implementation '${name}:${version}'`;
}

export function usageSnippets(name: string, version: string): UsageSnippet[] {
  return [
    { id: "maven", labelKey: "maven:usage.maven", code: dependencySnippet(name, version) },
    { id: "gradle-kotlin", labelKey: "maven:usage.gradleKotlin", code: gradleKotlinSnippet(name, version) },
    { id: "gradle-groovy", labelKey: "maven:usage.gradleGroovy", code: gradleGroovySnippet(name, version) },
  ];
}

export function dependencySnippet(name: string, version: string): string {
  const { groupId, artifactId } = splitCoordinates(name);
  return `<dependency>
  <groupId>${groupId}</groupId>
  <artifactId>${artifactId}</artifactId>
  <version>${version}</version>
</dependency>`;
}
