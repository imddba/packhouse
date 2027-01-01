import { useTranslation } from "react-i18next";

import { Field } from "@/components/page";
import { Select, Textarea } from "@/components/ui/input";
import type { FormatSettings, RepositoryFieldsProps, RepositoryType, SettingsValues } from "@/formats/types";

function scopesOf(text: string | undefined): string[] {
  return (text ?? "")
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export function toValues(settings: FormatSettings | undefined): SettingsValues {
  return {
    allowedScopes: (settings?.npm?.allowed_scopes ?? []).join("\n"),
    allowUnscoped: settings?.npm?.allow_unscoped === false ? "false" : "true",
  };
}

export function toSettings(values: SettingsValues, type: RepositoryType): FormatSettings | undefined {
  if (type !== "hosted") return undefined;
  return {
    npm: { allowed_scopes: scopesOf(values.allowedScopes), allow_unscoped: values.allowUnscoped !== "false" },
  };
}

export function NpmRepositoryFields({ type, field }: RepositoryFieldsProps) {
  const { t } = useTranslation("npm");
  if (type !== "hosted") return null;
  return (
    <>
      <Field label={t("settings.allowedScopes")} hint={t("settings.allowedScopesHint")}>
        <Textarea rows={2} placeholder="@company" {...field("allowedScopes")} />
      </Field>
      <Field label={t("settings.allowUnscoped")}>
        <Select {...field("allowUnscoped")}>
          <option value="true">{t("settings.unscopedAllowed")}</option>
          <option value="false">{t("settings.unscopedRejected")}</option>
        </Select>
      </Field>
    </>
  );
}
