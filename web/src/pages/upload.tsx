import { FileArchive, Upload } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Label, Select } from "@/components/ui/input";
import { useRepositories } from "@/features/repositories";
import { detectUpload, formatOf, uploadTargets, type DetectedUpload } from "@/formats";
import { formatBytes } from "@/lib/utils";

type Chosen = DetectedUpload & { files: File[]; key: number };

let chooseCounter = 0;

function FileChooser({ chosen, onChoose }: { chosen?: Chosen; onChoose: (files: File[]) => void }) {
  const { t } = useTranslation();
  return (
    <div className="grid gap-3">
      <Label className="cursor-pointer justify-center rounded-md border border-dashed p-8 text-muted-foreground hover:bg-muted/50">
        <Upload className="size-4" />
        {t(chosen?.files.length ? "upload.chooseOther" : "upload.chooseFiles")}
        <input
          type="file"
          multiple
          className="sr-only"
          aria-label={t("upload.chooseFiles")}
          onChange={(e) => {
            const files = Array.from(e.target.files ?? []);
            if (files.length) onChoose(files);
            e.target.value = "";
          }}
        />
      </Label>
      {chosen?.files.length ? (
        <ul className="grid gap-1">
          {chosen.files.map((f) => (
            <li key={`${f.name}-${f.size}`} className="flex items-center gap-2 text-sm">
              <FileArchive className="size-4 text-muted-foreground" />
              <span className="truncate font-medium">{f.name}</span>
              <span className="text-xs text-muted-foreground">{formatBytes(f.size)}</span>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

export function UploadPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const repos = useRepositories();
  const targets = uploadTargets(repos.data);
  const formats = [...new Set(targets.map((r) => r.format))];
  const requested = targets.find((r) => r.name === params.get("repository"));
  const [chosen, setChosen] = useState<Chosen>();
  const [manual, setManual] = useState("");
  const [selected, setSelected] = useState("");

  if (repos.isPending) return <Loading />;

  const format = manual || chosen?.format || (chosen ? "" : (requested?.format ?? ""));
  const matching = targets.filter((r) => r.format === format);
  const target =
    matching.find((r) => r.name === selected) ??
    matching.find((r) => r.name === requested?.name) ??
    matching[0];
  const Form = target ? formatOf(target.format).UploadForm : undefined;

  const choose = async (files: File[]) => {
    const detected = await detectUpload(files, formats);
    setManual("");
    setChosen({ ...detected, files, key: ++chooseCounter });
  };

  const picker = (
    <Field label={t("upload.repository")}>
      <Select value={target?.name ?? ""} onChange={(e) => setSelected(e.target.value)}>
        {matching.map((r) => (
          <option key={r.name} value={r.name}>
            {r.type === "group" ? `${r.name} → ${r.write_member}` : r.name}
          </option>
        ))}
      </Select>
    </Field>
  );

  return (
    <div className="mx-auto grid max-w-3xl gap-6">
      <PageHeader title={t("upload.title")} description={t("upload.description")} />
      <ErrorMessage error={repos.error} />
      {targets.length === 0 ? (
        <Empty>{t("upload.noTargets")}</Empty>
      ) : (
        <>
          <Card>
            <CardHeader>
              <CardTitle>{t("upload.step1")}</CardTitle>
              <CardDescription>{t("upload.step1Hint")}</CardDescription>
            </CardHeader>
            <CardContent className="grid gap-4">
              <FileChooser chosen={chosen} onChoose={(files) => void choose(files)} />
              {chosen?.format && !manual ? (
                <Alert variant="success">
                  {t("upload.detected", { format: formatOf(chosen.format).label })}
                </Alert>
              ) : null}
              {chosen && !chosen.format && !manual ? (
                <Alert>{t(chosen.ambiguous ? "upload.ambiguous" : "upload.undetected")}</Alert>
              ) : null}
              <Field label={t("upload.format")} hint={t("upload.formatHint")}>
                <Select value={manual} onChange={(e) => setManual(e.target.value)}>
                  <option value="">
                    {chosen?.format
                      ? t("upload.formatDetected", { format: formatOf(chosen.format).label })
                      : t("upload.formatAuto")}
                  </option>
                  {formats.map((f) => (
                    <option key={f} value={f}>
                      {formatOf(f).label}
                    </option>
                  ))}
                </Select>
              </Field>
            </CardContent>
          </Card>
          {target && Form ? (
            <Form
              key={`${target.format}-${chosen?.key ?? 0}`}
              repository={target.name}
              picker={picker}
              files={chosen?.format === target.format ? chosen.files : undefined}
              prefill={chosen?.format === target.format ? chosen.prefill : undefined}
            />
          ) : format ? (
            <Empty>{t("upload.noTargetsOfFormat", { format: formatOf(format).label })}</Empty>
          ) : (
            <Empty>{t("upload.chooseFirst")}</Empty>
          )}
        </>
      )}
    </div>
  );
}
