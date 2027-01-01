import { useTranslation } from "react-i18next";

import { CodeBlock } from "@/components/copy-button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import type { SetupPanelProps } from "@/formats/types";

import { versionPolicy } from "./settings";
import { distributionSnippet, settingsSnippet } from "./snippets";

export function MavenSetup({ repo }: SetupPanelProps) {
  const { t } = useTranslation("maven");
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("setup.title")}</CardTitle>
        <CardDescription>{t(repo.type === "hosted" ? "setup.deploy" : "setup.resolve")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-3">
        {repo.type === "hosted" ? (
          <CodeBlock code={distributionSnippet(repo.url, versionPolicy(repo) === "snapshot")} />
        ) : (
          <CodeBlock code={settingsSnippet(repo.url)} />
        )}
        <p className="text-xs text-muted-foreground">{t("setup.tokenHint")}</p>
      </CardContent>
    </Card>
  );
}
