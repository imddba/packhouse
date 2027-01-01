import { useTranslation } from "react-i18next";

export function Readme({ html, truncated }: { html: string; truncated: boolean }) {
  const { t } = useTranslation();
  return (
    <div className="grid gap-3">
      <div className="readme" data-testid="readme" dangerouslySetInnerHTML={{ __html: html }} />
      {truncated ? <p className="text-xs text-muted-foreground">{t("component.readmeTruncated")}</p> : null}
    </div>
  );
}
