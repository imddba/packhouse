import { FileArchive, Trash2, Upload } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Field } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { UploadFooter } from "@/components/upload-done";
import { usePortalUpload } from "@/features/upload";
import type { UploadFormProps } from "@/formats/types";
import { formatBytes } from "@/lib/utils";

import { NPM_TAG, packageOfPath } from "./snippets";
import { buildNpmForm } from "./upload";

export function NpmUploadForm({ repository, picker, files }: UploadFormProps) {
  const { t } = useTranslation("npm");
  const common = useTranslation().t;
  const [tarball, setTarball] = useState<File | undefined>(() => files?.find((f) => /\.tgz$/i.test(f.name)));
  const [tag, setTag] = useState("latest");
  const [missing, setMissing] = useState(false);
  const [badTag, setBadTag] = useState(false);
  const state = usePortalUpload(repository, () => setTarball(undefined));
  const uploaded = packageOfPath(state.upload.data?.assets[0]?.path);

  return (
    <form
      className="grid gap-6"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        const invalidTag = tag.trim() !== "" && !NPM_TAG.test(tag.trim());
        setMissing(!tarball);
        setBadTag(invalidTag);
        if (tarball && !invalidTag) state.upload.mutate(buildNpmForm(tag, tarball));
      }}
    >
      <Card>
        <CardHeader>
          <CardTitle>{t("upload.package")}</CardTitle>
          <CardDescription>{t("upload.packageHint")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          {picker}
          <Field
            label={t("upload.tag")}
            hint={t("upload.tagHint")}
            error={badTag ? t("upload.invalidTag") : undefined}
          >
            <Input placeholder="latest" value={tag} onChange={(e) => setTag(e.target.value)} />
          </Field>
          <div className="sm:col-span-2">
            {tarball ? (
              <div className="flex items-center gap-3 rounded-md border p-3">
                <FileArchive className="size-4 text-muted-foreground" />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-sm font-medium">{tarball.name}</p>
                  <p className="text-xs text-muted-foreground">{formatBytes(tarball.size)}</p>
                </div>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={common("upload.removeFile", { name: tarball.name })}
                  onClick={() => setTarball(undefined)}
                >
                  <Trash2 />
                </Button>
              </div>
            ) : (
              <Label className="cursor-pointer justify-center rounded-md border border-dashed p-6 text-muted-foreground hover:bg-muted/50">
                <Upload className="size-4" />
                {t("upload.tarball")}
                <input
                  type="file"
                  accept=".tgz,application/gzip,application/x-gzip"
                  className="sr-only"
                  aria-label={t("upload.tarball")}
                  onChange={(e) => {
                    const chosen = e.target.files?.[0];
                    if (chosen) {
                      setTarball(chosen);
                      setMissing(false);
                    }
                    e.target.value = "";
                  }}
                />
              </Label>
            )}
            {missing ? <p className="mt-2 text-xs text-destructive">{t("upload.noTarball")}</p> : null}
          </div>
        </CardContent>
      </Card>
      <UploadFooter format="npm" state={state} query={uploaded} />
    </form>
  );
}
