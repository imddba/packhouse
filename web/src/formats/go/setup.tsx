import { useTranslation } from "react-i18next";

import { CodeBlock } from "@/components/copy-button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useRepositories } from "@/features/repositories";
import { useSession } from "@/features/session";
import type { SetupPanelProps } from "@/formats/types";

import { GoDownload } from "./download";
import { goEnvSnippet, goPublishSnippet, netrcSnippet } from "./module";
import { useInternalPrefixes } from "./prefixes";

export function GoSetup({ repo, canPublish }: SetupPanelProps) {
  const { t } = useTranslation("go");
  const repos = useRepositories();
  const session = useSession();
  const prefixes = useInternalPrefixes(repo, repos.data);
  const group =
    repo.type === "group"
      ? undefined
      : repos.data?.find(
          (r) => r.format === repo.format && r.type === "group" && r.members?.includes(repo.name),
        );
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("setup.title")}</CardTitle>
        <CardDescription>{t("setup.resolve")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-3">
        <CodeBlock code={goEnvSnippet(repo.url, prefixes)} />
        {group ? (
          <p className="text-xs text-muted-foreground">
            {t("setup.useGroup", { name: group.name, url: group.url })}
          </p>
        ) : null}
        {prefixes.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t("setup.prefixPlaceholder")}</p>
        ) : null}
        <ul className="ml-4 list-disc text-xs text-muted-foreground">
          <li>{t("setup.proxyOnly")}</li>
          <li>{t("setup.noPrivate")}</li>
        </ul>
        <p className="text-sm">{t("setup.netrc")}</p>
        <CodeBlock code={netrcSnippet(repo.url, session.data?.username ?? "token")} />
        {canPublish ? (
          <>
            <p className="text-sm">{t("setup.publish")}</p>
            <GoDownload />
            <CodeBlock code={goPublishSnippet(repo.url)} />
          </>
        ) : null}
        <p className="text-xs text-muted-foreground">{t("setup.tokenHint")}</p>
      </CardContent>
    </Card>
  );
}
