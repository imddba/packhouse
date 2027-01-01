import { useTranslation } from "react-i18next";

import { CodeBlock } from "@/components/copy-button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useRepositories } from "@/features/repositories";
import type { SetupPanelProps } from "@/formats/types";

import { npmrcSnippet, publishConfigSnippet } from "./snippets";

export function NpmSetup({ repo, canPublish }: SetupPanelProps) {
  const { t } = useTranslation("npm");
  const repos = useRepositories();
  const group =
    repo.type === "group"
      ? undefined
      : repos.data?.find(
          (r) => r.format === repo.format && r.type === "group" && r.members?.includes(repo.name),
        );
  const publishing = canPublish && (repo.type === "hosted" || !!repo.write_member);
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("setup.title")}</CardTitle>
        <CardDescription>{t("setup.resolve")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-3">
        <CodeBlock code={npmrcSnippet(repo.url)} />
        {group ? (
          <p className="text-xs text-muted-foreground">
            {t("setup.useGroup", { name: group.name, url: group.url })}
          </p>
        ) : null}
        <ul className="ml-4 list-disc text-xs text-muted-foreground">
          <li>{t("setup.registryOnly")}</li>
          <li>{t("setup.noLogin")}</li>
          <li>{t("setup.otherClients")}</li>
        </ul>
        {publishing ? (
          <>
            <p className="text-sm">{t("setup.publish")}</p>
            <CodeBlock code={publishConfigSnippet(repo.url)} />
            <p className="text-xs text-muted-foreground">{t("setup.scopeHint")}</p>
          </>
        ) : null}
        <p className="text-xs text-muted-foreground">{t("setup.tokenHint")}</p>
      </CardContent>
    </Card>
  );
}
