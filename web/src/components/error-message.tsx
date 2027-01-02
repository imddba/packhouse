import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";

import { CopyButton } from "@/components/copy-button";
import { Alert } from "@/components/ui/alert";
import { explainError, type ErrorContext } from "@/lib/api-errors";

export type { ErrorContext } from "@/lib/api-errors";

export function errorText(t: TFunction, error: unknown, context?: ErrorContext): string {
  return explainError(t, error, context).message;
}

export function ErrorMessage({ error, context }: { error: unknown; context?: ErrorContext }) {
  const { t } = useTranslation();
  if (!error) return null;
  const explained = explainError(t, error, context);
  const server =
    explained.serverMessage && explained.serverMessage !== explained.message
      ? explained.serverMessage
      : undefined;
  return (
    <Alert variant="destructive">
      <p>{explained.message}</p>
      {server || explained.requestId ? (
        <details className="mt-2 text-xs" open={explained.expandDetails}>
          <summary className="cursor-pointer select-none">{t("apiErrors.details")}</summary>
          <dl className="mt-1 grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1">
            {server ? (
              <>
                <dt className="font-medium">{t("apiErrors.serverMessage")}</dt>
                <dd className="font-mono break-words">{server}</dd>
              </>
            ) : null}
            {explained.requestId ? (
              <>
                <dt className="font-medium">{t("apiErrors.requestId")}</dt>
                <dd className="flex items-center gap-1 font-mono">
                  <span className="truncate">{explained.requestId}</span>
                  <CopyButton value={explained.requestId} ariaLabel={t("apiErrors.copyRequestId")} />
                </dd>
              </>
            ) : null}
          </dl>
        </details>
      ) : null}
    </Alert>
  );
}
