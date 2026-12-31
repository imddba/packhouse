import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";

import { ApiError } from "@/api/client";
import { Alert } from "@/components/ui/alert";

export function errorText(t: TFunction, error: unknown): string {
  if (error instanceof ApiError) {
    const translated = t(`errors.${error.code}`, { defaultValue: "" });
    if (error.code === "invalid_argument" || error.code === "conflict" || !translated) {
      return error.message || translated;
    }
    return translated;
  }
  return error instanceof Error ? error.message : String(error);
}

export function ErrorMessage({ error }: { error: unknown }) {
  const { t } = useTranslation();
  if (!error) return null;
  return <Alert variant="destructive">{errorText(t, error)}</Alert>;
}
