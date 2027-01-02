import { CheckCircle2, Upload } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import type { UploadResult } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import type { PortalUpload } from "@/features/upload";
import { fileName } from "@/lib/utils";

function UploadDone({ result, query }: { result: UploadResult; query: string }) {
  const { t } = useTranslation();
  return (
    <Alert variant="success">
      <p className="mb-2 flex items-center gap-2 font-medium">
        <CheckCircle2 className="size-4" />
        {t("upload.done", { count: result.assets.length, repository: result.repository })}
      </p>
      <ul className="ml-6 list-disc font-mono text-xs">
        {result.assets.map((a) => (
          <li key={a.id}>{fileName(a.path)}</li>
        ))}
      </ul>
      <Link className="mt-2 inline-block text-sm underline" to={`/search?q=${encodeURIComponent(query)}`}>
        {t("upload.viewComponent")}
      </Link>
    </Alert>
  );
}

function UploadProgress({ value }: { value: number }) {
  const { t } = useTranslation();
  return (
    <progress
      className="h-2 w-full accent-primary"
      aria-label={t("upload.submit")}
      max={100}
      value={Math.round(value * 100)}
    />
  );
}

export function UploadFooter({
  state,
  query,
  format,
}: {
  state: PortalUpload;
  query: string;
  format: string;
}) {
  const { t } = useTranslation();
  const { upload, progress } = state;
  return (
    <>
      <ErrorMessage error={upload.error} context={{ operation: "upload", format }} />
      {upload.isPending ? <UploadProgress value={progress} /> : null}
      {upload.data ? <UploadDone result={upload.data} query={query} /> : null}
      <div>
        <Button type="submit" disabled={upload.isPending}>
          <Upload />
          {t("upload.submit")}
        </Button>
      </div>
    </>
  );
}
