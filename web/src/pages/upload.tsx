import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Select } from "@/components/ui/input";
import { useRepositories } from "@/features/repositories";
import { formatOf, uploadTargets } from "@/formats";

export function UploadPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const repos = useRepositories();
  const targets = uploadTargets(repos.data);
  const [selected, setSelected] = useState("");
  const requested = targets.find((r) => r.name === params.get("repository"));
  const target = targets.find((r) => r.name === selected) ?? requested ?? targets[0];

  if (repos.isPending) return <Loading />;

  const Form = target ? formatOf(target.format).UploadForm : undefined;

  const picker = (
    <Field label={t("upload.repository")}>
      <Select value={target?.name ?? ""} onChange={(e) => setSelected(e.target.value)}>
        {targets.map((r) => (
          <option key={r.name} value={r.name}>
            {r.type === "group" ? `${r.name} → ${r.write_member}` : r.name} ({r.format})
          </option>
        ))}
      </Select>
    </Field>
  );

  return (
    <div className="mx-auto grid max-w-3xl gap-6">
      <PageHeader title={t("upload.title")} description={t("upload.description")} />
      <ErrorMessage error={repos.error} />
      {target && Form ? (
        <Form key={target.format} repository={target.name} picker={picker} />
      ) : (
        <Empty>{t("upload.noTargets")}</Empty>
      )}
    </div>
  );
}
