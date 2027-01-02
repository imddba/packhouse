import { CodeBlock } from "@/components/copy-button";
import { Callout, ClientVersions, GuideList, GuideTerms, GuideText } from "@/components/guide";
import { useSession } from "@/features/session";
import type { FormatGuide, GuideProps } from "@/formats/types";

import { GoDownload } from "./download";
import {
  goCurlPublishSnippet,
  goEnvSnippet,
  goPublishSnippet,
  netrcSnippet,
  PLACEHOLDER_PREFIX,
} from "./module";
import { useInternalPrefixes } from "./prefixes";

function Install({ install, repositories }: GuideProps) {
  const session = useSession();
  const prefixes = useInternalPrefixes(install, repositories);
  return (
    <>
      <GuideText k="go:guide.install.intro" />
      <CodeBlock code={goEnvSnippet(install.url, prefixes)} />
      {prefixes.length === 0 ? <GuideText k="go:setup.prefixPlaceholder" /> : null}
      <GuideList k="go:guide.install.items" />
      <GuideText k="go:guide.install.netrc" />
      <CodeBlock code={netrcSnippet(install.url, session.data?.username ?? "token")} />
    </>
  );
}

function Publish({ publish, repositories }: GuideProps) {
  const prefix = useInternalPrefixes(publish, repositories)[0] ?? `${PLACEHOLDER_PREFIX}/team`;
  return (
    <>
      <GuideText k="go:guide.publish.intro" />
      <GoDownload />
      <GuideText k="go:guide.publish.run" />
      <CodeBlock code={goPublishSnippet(publish.url)} />
      <GuideList k="go:guide.publish.items" />
      <Callout>
        <GuideText as="span" k="go:guide.publish.namespace" />
      </Callout>
      <GuideText k="go:guide.publish.curl" />
      <CodeBlock code={goCurlPublishSnippet(publish.url, `${prefix}/lib`)} />
    </>
  );
}

function Upload() {
  return <GuideList k="go:guide.upload.items" />;
}

function Metadata() {
  return <GuideList k="go:guide.metadata.items" />;
}

function Clients() {
  return (
    <>
      <ClientVersions rows={[{ client: "Go", minimum: "1.21" }]} />
      <GuideText k="go:guide.clients.note" />
    </>
  );
}

function Errors() {
  return <GuideTerms k="go:guide.errors" />;
}

function Notes() {
  return <GuideList k="go:guide.notes" />;
}

export const goGuide: FormatGuide = {
  summaryKey: "go:guide.summary",
  credentials: { section: "install", labelKey: "go:guide.credentials" },
  defaults: { install: "go-group", publish: "go-hosted" },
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
