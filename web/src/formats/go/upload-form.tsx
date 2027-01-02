import { zodResolver } from "@hookform/resolvers/zod";
import { FileArchive, Trash2, Upload } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { CodeBlock } from "@/components/copy-button";
import { Field } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { UploadFooter } from "@/components/upload-done";
import { useRepositories } from "@/features/repositories";
import { usePortalUpload } from "@/features/upload";
import type { UploadFormProps } from "@/formats/types";
import { formatBytes } from "@/lib/utils";

import { GoDownload } from "./download";
import {
  GO_MODULE,
  GO_VERSION,
  goPublishSnippet,
  parseGoModModule,
  readZipPrefix,
  versionFromZipName,
} from "./module";
import { buildGoForm } from "./upload";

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

const NO_PREFILL = {};

export function GoUploadForm({ repository, picker, files, prefill = NO_PREFILL }: UploadFormProps) {
  const { t } = useTranslation("go");
  const [zip, setZip] = useState<File | undefined>(() => files?.find((f) => /\.zip$/i.test(f.name)));
  const [mod, setMod] = useState<File | undefined>(() => files?.find((f) => /\.mod$/i.test(f.name)));
  const [missingZip, setMissingZip] = useState(false);
  const url = useRepositories().data?.find((r) => r.name === repository)?.url;
  const state = usePortalUpload(repository, () => {
    setZip(undefined);
    setMod(undefined);
  });

  const schema = z.object({
    module: z.string().trim().regex(GO_MODULE, t("upload.invalidModule")),
    version: z.string().trim().regex(GO_VERSION, t("upload.invalidVersion")),
  });
  type Values = z.infer<typeof schema>;
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { module: prefill.module ?? "", version: prefill.version ?? "" },
  });
  const errors = form.formState.errors;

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
          if (zip) state.upload.mutate(buildGoForm(values, { zip, mod }));
        },
        () => setMissingZip(!zip),
      )}
    >
      <Card>
        <CardHeader>
          <CardTitle>{t("upload.module")}</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          {picker}
          <Field label={t("upload.modulePath")} error={errors.module?.message}>
            <Input placeholder="git.example.com/team/lib" {...form.register("module")} />
          </Field>
          <Field label={t("upload.version")} error={errors.version?.message} hint={t("upload.versionHint")}>
            <Input placeholder="v1.2.3" {...form.register("version")} />
          </Field>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("upload.files")}</CardTitle>
          <CardDescription>{t("upload.filesHint")}</CardDescription>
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
      <Card>
        <CardHeader>
          <CardTitle>{t("download.title")}</CardTitle>
          <CardDescription>{t("download.hint")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3">
          <GoDownload />
          {url ? (
            <>
              <p className="text-sm">{t("download.publish")}</p>
              <CodeBlock code={goPublishSnippet(url)} />
            </>
          ) : null}
        </CardContent>
      </Card>
      <UploadFooter format="go" state={state} query={form.getValues("module")} />
    </form>
  );
}
