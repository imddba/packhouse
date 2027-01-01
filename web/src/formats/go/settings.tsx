import { useTranslation } from "react-i18next";

import { Field } from "@/components/page";
import { Input } from "@/components/ui/input";
import type { FormatSettings, RepositoryFieldsProps, RepositoryType, SettingsValues } from "@/formats/types";

export function toValues(settings: FormatSettings | undefined): SettingsValues {
  return { sumdbName: settings?.go?.sumdb_name ?? "", sumdbUrl: settings?.go?.sumdb_url ?? "" };
}

export function toSettings(values: SettingsValues, type: RepositoryType): FormatSettings | undefined {
  if (type !== "proxy") return undefined;
  return {
    go: { sumdb_name: (values.sumdbName ?? "").trim(), sumdb_url: (values.sumdbUrl ?? "").trim() },
  };
}

export function GoRepositoryFields({ type, field }: RepositoryFieldsProps) {
  const { t } = useTranslation("go");
  if (type !== "proxy") return null;
  return (
    <>
      <Field label={t("settings.sumdbName")} hint={t("settings.sumdbNameHint")}>
        <Input placeholder="sum.golang.org" {...field("sumdbName")} />
      </Field>
      <Field label={t("settings.sumdbUrl")} hint={t("settings.sumdbUrlHint")}>
        <Input placeholder="https://sum.golang.org" {...field("sumdbUrl")} />
      </Field>
    </>
  );
}
