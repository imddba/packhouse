import { useTranslation } from "react-i18next";

import type { Repository } from "@/api/client";
import { Field } from "@/components/page";
import { Select } from "@/components/ui/input";
import type { FormatSettings, RepositoryFieldsProps, RepositoryType, SettingsValues } from "@/formats/types";

const VERSION_POLICIES = ["release", "snapshot", "mixed"] as const;

type VersionPolicy = (typeof VERSION_POLICIES)[number];

export function versionPolicy(r: Repository): VersionPolicy | undefined {
  return r.settings?.maven?.version_policy;
}

function isVersionPolicy(v: string | undefined): v is VersionPolicy {
  return VERSION_POLICIES.some((p) => p === v);
}

export function toValues(settings: FormatSettings | undefined): SettingsValues {
  return { versionPolicy: settings?.maven?.version_policy ?? "release" };
}

export function toSettings(values: SettingsValues, type: RepositoryType): FormatSettings | undefined {
  if (type !== "hosted") return undefined;
  const policy = values.versionPolicy;
  return { maven: { version_policy: isVersionPolicy(policy) ? policy : "release" } };
}

export function policyKey(r: Repository): string | undefined {
  const policy = r.type === "hosted" ? versionPolicy(r) : undefined;
  return policy ? `maven:versionPolicy.${policy}` : undefined;
}

export function MavenRepositoryFields({ type, field }: RepositoryFieldsProps) {
  const { t } = useTranslation("maven");
  if (type !== "hosted") return null;
  return (
    <Field label={t("settings.versionPolicy")}>
      <Select {...field("versionPolicy")}>
        {VERSION_POLICIES.map((v) => (
          <option key={v} value={v}>
            {t(`versionPolicy.${v}`)}
          </option>
        ))}
      </Select>
    </Field>
  );
}
