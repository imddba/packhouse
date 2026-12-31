import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FileArchive, Trash2, Upload } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ErrorMessage } from "@/components/error-message";
import { Field } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { UploadDone, UploadProgress } from "@/components/upload-done";
import { GO_MODULE, GO_VERSION, parseGoModModule, readZipPrefix, versionFromZipName } from "@/features/gomod";
import { uploadGo } from "@/features/upload";
import { formatBytes } from "@/lib/utils";

function FilePicker({
  label,
  accept,
  file,
  onChoose,
  onRemove,
}: {
  label: string;
  accept: string;
  file?: File;
  onChoose: (file: File) => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  if (file) {
    return (
      <div className="flex items-center gap-3 rounded-md border p-3">
        <FileArchive className="size-4 text-muted-foreground" />
        <div className="min-w-0 flex-1">
          <p className="truncate text-sm font-medium">{file.name}</p>
          <p className="text-xs text-muted-foreground">
            {label} · {formatBytes(file.size)}
          </p>
        </div>
        <Button
          variant="ghost"
          size="icon"
          aria-label={t("upload.removeFile", { name: file.name })}
          onClick={onRemove}
        >
          <Trash2 />
        </Button>
      </div>
    );
  }
  return (
    <Label className="cursor-pointer justify-center rounded-md border border-dashed p-6 text-muted-foreground hover:bg-muted/50">
      <Upload className="size-4" />
      {label}
      <input
        type="file"
        accept={accept}
        className="sr-only"
        aria-label={label}
        onChange={(e) => {
          const chosen = e.target.files?.[0];
          if (chosen) onChoose(chosen);
          e.target.value = "";
        }}
      />
    </Label>
  );
}

export function GoUploadForm({ repository, picker }: { repository: string; picker: ReactNode }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [zip, setZip] = useState<File>();
  const [mod, setMod] = useState<File>();
  const [missingZip, setMissingZip] = useState(false);
  const [progress, setProgress] = useState(0);

  const schema = z.object({
    module: z.string().trim().regex(GO_MODULE, t("upload.invalidModule")),
    version: z.string().trim().regex(GO_VERSION, t("upload.invalidGoVersion")),
  });
  type Values = z.infer<typeof schema>;
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { module: "", version: "" },
  });
  const errors = form.formState.errors;

  const upload = useMutation({
    mutationFn: ({ values, file }: { values: Values; file: File }) => {
      setProgress(0);
      return uploadGo(repository, values, { zip: file, mod }, setProgress);
    },
    onSuccess: () => {
      setZip(undefined);
      setMod(undefined);
      void qc.invalidateQueries({ queryKey: ["components"] });
      void qc.invalidateQueries({ queryKey: ["browse"] });
    },
  });

  const fill = (name: keyof Values, value: string, overwrite: boolean) => {
    if (!value || (!overwrite && form.getValues(name).trim())) return;
    form.setValue(name, value, { shouldValidate: form.formState.isSubmitted });
  };

  const chooseZip = async (file: File) => {
    setZip(file);
    setMissingZip(false);
    const found = await readZipPrefix(file);
    fill("module", found?.module ?? "", false);
    fill("version", found?.version ?? versionFromZipName(file.name), false);
  };

  const chooseMod = async (file: File) => {
    setMod(file);
    fill("module", parseGoModModule(await file.text()), true);
  };

  return (
    <form
      className="grid gap-6"
      noValidate
      onSubmit={form.handleSubmit(
        (values) => {
          setMissingZip(!zip);
          if (zip) upload.mutate({ values, file: zip });
        },
        () => setMissingZip(!zip),
      )}
    >
      <Card>
        <CardHeader>
          <CardTitle>{t("upload.goModule")}</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          {picker}
          <Field label={t("upload.modulePath")} error={errors.module?.message}>
            <Input placeholder="git.example.com/team/lib" {...form.register("module")} />
          </Field>
          <Field label="version" error={errors.version?.message} hint={t("upload.goVersionHint")}>
            <Input placeholder="v1.2.3" {...form.register("version")} />
          </Field>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("upload.files")}</CardTitle>
          <CardDescription>{t("upload.goFilesHint")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3">
          <FilePicker
            label={t("upload.moduleZip")}
            accept=".zip,application/zip"
            file={zip}
            onChoose={(f) => void chooseZip(f)}
            onRemove={() => setZip(undefined)}
          />
          {missingZip ? <p className="text-xs text-destructive">{t("upload.noZip")}</p> : null}
          <FilePicker
            label={t("upload.goMod")}
            accept=".mod"
            file={mod}
            onChoose={(f) => void chooseMod(f)}
            onRemove={() => setMod(undefined)}
          />
        </CardContent>
      </Card>
      <ErrorMessage error={upload.error} />
      {upload.isPending ? <UploadProgress value={progress} /> : null}
      {upload.data ? <UploadDone result={upload.data} query={form.getValues("module")} /> : null}
      <div>
        <Button type="submit" disabled={upload.isPending}>
          <Upload />
          {t("upload.submit")}
        </Button>
      </div>
    </form>
  );
}
