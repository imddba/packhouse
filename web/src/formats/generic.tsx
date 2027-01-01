import { useTranslation } from "react-i18next";

import { CodeBlock } from "@/components/copy-button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import type { FormatDescriptor, SetupPanelProps } from "@/formats/types";

function GenericSetup({ repo }: SetupPanelProps) {
  const { t } = useTranslation();
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("setup.title")}</CardTitle>
        <CardDescription>{t("setup.generic")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-3">
        <CodeBlock code={repo.url} />
      </CardContent>
    </Card>
  );
}

export function genericFormat(name: string): FormatDescriptor {
  return {
    name,
    label: name,
    upstreamPlaceholder: "https://",
    allowedNamesHintKey: "admin.allowedNamesHint",
    SetupPanel: GenericSetup,
  };
}
