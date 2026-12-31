import { CheckCircle2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import type { UploadResult } from "@/api/client";
import { Alert } from "@/components/ui/alert";
import { fileName } from "@/features/maven";

export function UploadDone({ result, query }: { result: UploadResult; query: string }) {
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

export function UploadProgress({ value }: { value: number }) {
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
