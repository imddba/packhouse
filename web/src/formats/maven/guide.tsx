import { CodeBlock } from "@/components/copy-button";
import { Callout, ClientVersions, GuideList, GuideTerms, GuideText } from "@/components/guide";
import type { FormatGuide, GuideProps } from "@/formats/types";

import { versionPolicy } from "./settings";
import { deploySnippet, gradleRepositorySnippet, settingsSnippet } from "./snippets";

const pomMetadata = `<description>Shared HTTP client for internal services</description>
<url>https://docs.example.com/http-client</url>
<licenses>
  <license><name>Apache-2.0</name></license>
</licenses>
<scm>
  <url>https://git.example.com/team/http-client</url>
</scm>
<developers>
  <developer><name>Ann Lee</name><email>ann@example.com</email></developer>
</developers>`;

function isSnapshot(r: GuideProps["publish"]): boolean {
  return versionPolicy(r) === "snapshot";
}

function deployTargets({ publish, repositories }: GuideProps) {
  const hosted = [publish, ...repositories].filter(
    (r) => r.type === "hosted" && r.write_policy !== "read_only",
  );
  return {
    release: hosted.find((r) => !isSnapshot(r))?.url,
    snapshot: hosted.find(isSnapshot)?.url,
  };
}

function Install({ install }: GuideProps) {
  return (
    <>
      <GuideText k="maven:guide.install.intro" />
      <CodeBlock code={settingsSnippet(install.url)} />
      <GuideList k="maven:guide.install.items" />
      <GuideText k="maven:guide.install.gradle" />
      <CodeBlock code={gradleRepositorySnippet(install.url)} />
    </>
  );
}

function Publish(props: GuideProps) {
  const { release, snapshot } = deployTargets(props);
  return (
    <>
      <GuideText k="maven:guide.publish.intro" />
      <CodeBlock code={deploySnippet(release, snapshot)} />
      <CodeBlock code="mvn deploy" />
      {snapshot ? null : (
        <Callout>
          <GuideText as="span" k="maven:guide.publish.noSnapshot" />
        </Callout>
      )}
      <GuideList k="maven:guide.publish.items" />
    </>
  );
}

function Upload() {
  return <GuideList k="maven:guide.upload.items" />;
}

function Metadata() {
  return (
    <>
      <GuideText k="maven:guide.metadata.intro" />
      <GuideList k="maven:guide.metadata.items" />
      <CodeBlock code={pomMetadata} />
    </>
  );
}

function Clients() {
  return (
    <>
      <ClientVersions rows={[{ client: "Maven", minimum: "3.6.3" }]} />
      <GuideText k="maven:guide.clients.note" />
    </>
  );
}

function Errors() {
  return <GuideTerms k="maven:guide.errors" />;
}

function Notes() {
  return <GuideList k="maven:guide.notes" />;
}

export const mavenGuide: FormatGuide = {
  summaryKey: "maven:guide.summary",
  credentials: { section: "install", labelKey: "maven:guide.credentials" },
  defaults: { install: "maven-public", publish: "maven-releases" },
  sections: [
    { id: "install", titleKey: "guide.sections.install", Body: Install },
    { id: "publish", titleKey: "guide.sections.publish", Body: Publish },
    { id: "upload", titleKey: "guide.sections.upload", Body: Upload },
    { id: "metadata", titleKey: "guide.sections.metadata", Body: Metadata },
    { id: "clients", titleKey: "guide.sections.clients", Body: Clients },
    { id: "errors", titleKey: "guide.sections.errors", Body: Errors },
    { id: "notes", titleKey: "guide.sections.notes", Body: Notes },
  ],
};
