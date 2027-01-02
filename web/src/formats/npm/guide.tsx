import { CodeBlock } from "@/components/copy-button";
import { Callout, ClientVersions, GuideList, GuideTerms, GuideText } from "@/components/guide";
import type { FormatGuide, GuideProps } from "@/formats/types";

import { authTokenLine, npmrcSnippet, publishConfigSnippet } from "./snippets";

function Install({ install }: GuideProps) {
  return (
    <>
      <GuideText k="npm:guide.install.intro" />
      <CodeBlock code={npmrcSnippet(install.url)} />
      <GuideList k="npm:guide.install.items" />
      <GuideText k="npm:guide.install.scoped" />
      <CodeBlock code={npmrcSnippet(install.url, "@company")} />
      <Callout>
        <GuideText as="span" k="npm:guide.install.replaceHost" />
      </Callout>
    </>
  );
}

function Publish({ install, publish }: GuideProps) {
  return (
    <>
      <GuideText k="npm:guide.publish.intro" />
      <CodeBlock code={publishConfigSnippet(publish.url)} />
      {publish.url === install.url ? null : (
        <>
          <GuideText k="npm:guide.publish.auth" />
          <CodeBlock code={`${npmrcSnippet(install.url)}\n${authTokenLine(publish.url)}`} />
        </>
      )}
      <CodeBlock code={"npm publish\nnpm publish --tag beta"} />
      <GuideList k="npm:guide.publish.items" />
    </>
  );
}

function Commands() {
  return <GuideTerms k="npm:guide.commands" columns={["guide.commandColumn", "guide.supportColumn"]} />;
}

function Upload() {
  return <GuideList k="npm:guide.upload.items" />;
}

function Metadata() {
  return <GuideList k="npm:guide.metadata.items" />;
}

function Clients() {
  return (
    <>
      <ClientVersions
        rows={[
          { client: "npm", minimum: "9" },
          { client: "pnpm", minimum: "8" },
          { client: "Yarn", minimum: "1.22" },
        ]}
      />
      <GuideText k="npm:guide.clients.note" />
    </>
  );
}

function Errors() {
  return <GuideTerms k="npm:guide.errors" />;
}

function Notes() {
  return <GuideList k="npm:guide.notes" />;
}

export const npmGuide: FormatGuide = {
  summaryKey: "npm:guide.summary",
  credentials: { section: "install", labelKey: "npm:guide.credentials" },
  defaults: { install: "npm-group", publish: "npm-hosted" },
  sections: [
    { id: "install", titleKey: "guide.sections.install", Body: Install },
    { id: "publish", titleKey: "guide.sections.publish", Body: Publish },
    { id: "commands", titleKey: "guide.sections.commands", Body: Commands },
    { id: "upload", titleKey: "guide.sections.upload", Body: Upload },
    { id: "metadata", titleKey: "guide.sections.metadata", Body: Metadata },
    { id: "clients", titleKey: "guide.sections.clients", Body: Clients },
    { id: "errors", titleKey: "guide.sections.errors", Body: Errors },
    { id: "notes", titleKey: "guide.sections.notes", Body: Notes },
  ],
};
