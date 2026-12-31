import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Trash2, Upload } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";
import { z } from "zod";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Select } from "@/components/ui/input";
import { UploadDone, UploadProgress } from "@/components/upload-done";
import { uploadTargets, useRepositories } from "@/features/repositories";
import { guessFile, uploadMaven, type UploadFile } from "@/features/upload";
import { formatBytes } from "@/lib/utils";

import { GoUploadForm } from "./upload-go";

const COORD = /^[A-Za-z0-9_.-]+$/;
let counter = 0;
const nextId = () => ++counter;

type FileRow = UploadFile & { id: number };

function MavenUploadForm({ repository, picker }: { repository: string; picker: ReactNode }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [files, setFiles] = useState<FileRow[]>([]);
  const [progress, setProgress] = useState(0);
  const [missingFiles, setMissingFiles] = useState(false);

  const schema = z.object({
    groupId: z.string().trim().regex(COORD, t("upload.invalidCoordinate")),
    artifactId: z.string().trim().regex(COORD, t("upload.invalidCoordinate")),
    version: z
      .string()
      .trim()
      .regex(COORD, t("upload.invalidCoordinate"))
      .refine((v) => !v.toUpperCase().endsWith("-SNAPSHOT"), t("upload.noSnapshot")),
    packaging: z.string().trim(),
    generatePom: z.boolean(),
  });
  type Values = z.infer<typeof schema>;
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: {
      groupId: "",
      artifactId: "",
      version: "",
      packaging: "jar",
      generatePom: true,
    },
  });
  const errors = form.formState.errors;
  const [artifactId, version] = useWatch({ control: form.control, name: ["artifactId", "version"] });
  const hasPom = files.some((f) => f.extension === "pom" && !f.classifier);

  const upload = useMutation({
    mutationFn: (v: Values) => {
      setProgress(0);
      return uploadMaven(repository, { ...v, generatePom: v.generatePom && !hasPom }, files, setProgress);
    },
    onSuccess: () => {
      setFiles([]);
      void qc.invalidateQueries({ queryKey: ["components"] });
      void qc.invalidateQueries({ queryKey: ["browse"] });
    },
  });

  const addFiles = (list: FileList | null) => {
    if (!list) return;
    const added = Array.from(list).map((file) => ({
      id: nextId(),
      file,
      ...guessFile(file.name, artifactId, version),
    }));
    setFiles((prev) => [...prev, ...added]);
    setMissingFiles(false);
  };
  const updateFile = (i: number, patch: Partial<UploadFile>) =>
    setFiles((prev) => prev.map((f, j) => (j === i ? { ...f, ...patch } : f)));

  return (
    <form
      className="grid gap-6"
      noValidate
      onSubmit={form.handleSubmit(
        (v) => {
          setMissingFiles(files.length === 0);
          if (files.length > 0) upload.mutate(v);
        },
        () => setMissingFiles(files.length === 0),
      )}
    >
      <Card>
        <CardHeader>
          <CardTitle>{t("upload.coordinates")}</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          {picker}
          <Field label="packaging">
            <Input placeholder="jar" {...form.register("packaging")} />
          </Field>
          <Field label="groupId" error={errors.groupId?.message}>
            <Input placeholder="com.company.team" {...form.register("groupId")} />
          </Field>
          <Field label="artifactId" error={errors.artifactId?.message}>
            <Input placeholder="my-library" {...form.register("artifactId")} />
          </Field>
          <Field label="version" error={errors.version?.message} hint={t("upload.releaseOnly")}>
            <Input placeholder="1.0.0" {...form.register("version")} />
          </Field>
          <div className="flex items-end pb-2">
            <Label>
              <input type="checkbox" disabled={hasPom} {...form.register("generatePom")} />
              {t(hasPom ? "upload.pomIncluded" : "upload.generatePom")}
            </Label>
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("upload.files")}</CardTitle>
          <CardDescription>{t("upload.filesHint")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3">
          {files.map((f, i) => (
            <div
              key={f.id}
              className="grid items-end gap-2 rounded-md border p-3 sm:grid-cols-[1fr_9rem_7rem_auto]"
            >
              <div className="min-w-0">
                <p className="truncate text-sm font-medium">{f.file.name}</p>
                <p className="text-xs text-muted-foreground">{formatBytes(f.file.size)}</p>
              </div>
              <Field label="classifier">
                <Input value={f.classifier} onChange={(e) => updateFile(i, { classifier: e.target.value })} />
              </Field>
              <Field label="extension">
                <Input value={f.extension} onChange={(e) => updateFile(i, { extension: e.target.value })} />
              </Field>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t("upload.removeFile", { name: f.file.name })}
                onClick={() => setFiles((prev) => prev.filter((_, j) => j !== i))}
              >
                <Trash2 />
              </Button>
            </div>
          ))}
          <Label className="cursor-pointer justify-center rounded-md border border-dashed p-6 text-muted-foreground hover:bg-muted/50">
            <Upload className="size-4" />
            {t("upload.chooseFiles")}
            <input
              type="file"
              multiple
              className="sr-only"
              aria-label={t("upload.chooseFiles")}
              onChange={(e) => {
                addFiles(e.target.files);
                e.target.value = "";
              }}
            />
          </Label>
          {missingFiles ? <p className="text-xs text-destructive">{t("upload.noFiles")}</p> : null}
        </CardContent>
      </Card>
      <ErrorMessage error={upload.error} />
      {upload.isPending ? <UploadProgress value={progress} /> : null}
      {upload.data ? <UploadDone result={upload.data} query={form.getValues("artifactId")} /> : null}
      <div>
        <Button type="submit" disabled={upload.isPending}>
          <Upload />
          {t("upload.submit")}
        </Button>
      </div>
    </form>
  );
}

export function UploadPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const repos = useRepositories();
  const targets = uploadTargets(repos.data);
  const [selected, setSelected] = useState("");
  const requested = targets.find((r) => r.name === params.get("repository"));
  const target = targets.find((r) => r.name === selected) ?? requested ?? targets[0];

  if (repos.isPending) return <Loading />;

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
      {!target ? (
        <Empty>{t("upload.noTargets")}</Empty>
      ) : target.format === "go" ? (
        <GoUploadForm key="go" repository={target.name} picker={picker} />
      ) : (
        <MavenUploadForm key="maven" repository={target.name} picker={picker} />
      )}
    </div>
  );
}
