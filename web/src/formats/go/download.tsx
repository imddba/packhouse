import { useTranslation } from "react-i18next";

import { CodeBlock } from "@/components/copy-button";
import { useSystemInfo } from "@/features/session";
import { formatBytes } from "@/lib/utils";

import { goDownloadSnippet } from "./module";

export function GoDownload() {
  const { t } = useTranslation("go");
  const info = useSystemInfo();
  if (!info.data) return null;
  const files = info.data.downloads ?? [];
  if (files.length === 0) return <p className="text-sm text-muted-foreground">{t("download.none")}</p>;
  return (
    <div className="grid gap-2">
      <p className="text-sm leading-relaxed">{t("download.intro")}</p>
      <CodeBlock code={goDownloadSnippet(info.data.base_url)} />
      <p className="text-xs text-muted-foreground">
        {t("download.available")}{" "}
        {files.map((f, i) => (
          <span key={f.name}>
            {i > 0 ? ", " : null}
            <a className="font-mono text-primary hover:underline" href={`/downloads/${f.name}`} download>
              {f.name}
            </a>{" "}
            ({formatBytes(f.size)})
          </span>
        ))}
      </p>
    </div>
  );
}
