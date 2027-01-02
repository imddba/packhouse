import { Flame } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { ErrorMessage } from "@/components/error-message";
import { Button } from "@/components/ui/button";
import { Input, Label, Textarea } from "@/components/ui/input";
import { usePurge, type PurgeRequest, type PurgeResult } from "@/features/purge";

export type Confirmation = { label: string; expected: string };

type Props = {
  title: string;
  request: Omit<PurgeRequest, "reason" | "deny">;
  confirmations: Confirmation[];
  allowDeny?: boolean;
  onClose: () => void;
  onPurged?: (result: PurgeResult) => void;
};

export function PurgeDialog({ title, request, confirmations, allowDeny, onClose, onPurged }: Props) {
  const { t } = useTranslation();
  const titleId = useId();
  const purge = usePurge();
  const [reason, setReason] = useState("");
  const [typed, setTyped] = useState<string[]>(() => confirmations.map(() => ""));
  const [deny, setDeny] = useState(false);
  const confirmed = confirmations.every((c, i) => typed[i]?.trim() === c.expected);
  const ready = reason.trim() !== "" && confirmed && !purge.isPending;

  return (
    <div className="fixed inset-0 z-50 grid place-items-center bg-black/40 p-4">
      <dialog
        open
        aria-modal="true"
        aria-labelledby={titleId}
        className="static m-0 grid w-full max-w-lg gap-4 rounded-lg border bg-card p-6 text-card-foreground shadow-lg"
      >
        <h2 id={titleId} className="text-lg font-semibold">
          {title}
        </h2>
        <p className="text-sm text-destructive">{t("purge.warning")}</p>
        <form
          className="grid gap-4"
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            if (!ready) return;
            purge.mutate(
              { ...request, reason: reason.trim(), ...(allowDeny ? { deny } : {}) },
              {
                onSuccess: (result) => {
                  onPurged?.(result);
                  onClose();
                },
              },
            );
          }}
        >
          <label className="grid gap-1.5">
            <span className="text-sm font-medium">{t("purge.reason")}</span>
            <Textarea value={reason} maxLength={1000} onChange={(e) => setReason(e.target.value)} />
          </label>
          {confirmations.map((c, i) => (
            <label key={c.label} className="grid gap-1.5">
              <span className="text-sm font-medium">
                {t("purge.typeToConfirm", { label: c.label, value: c.expected })}
              </span>
              <Input
                aria-label={c.label}
                autoComplete="off"
                className="font-mono"
                value={typed[i] ?? ""}
                onChange={(e) => setTyped((prev) => prev.map((v, j) => (j === i ? e.target.value : v)))}
              />
            </label>
          ))}
          {allowDeny ? (
            <Label>
              <input type="checkbox" checked={deny} onChange={(e) => setDeny(e.target.checked)} />
              {t("purge.deny")}
            </Label>
          ) : null}
          <ErrorMessage error={purge.error} context={{ operation: "purge" }} />
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" variant="destructive" disabled={!ready}>
              <Flame />
              {t("purge.submit")}
            </Button>
          </div>
        </form>
      </dialog>
    </div>
  );
}
