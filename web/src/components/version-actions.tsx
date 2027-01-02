import { Archive, ArchiveRestore, Ellipsis, Flame, Trash2 } from "lucide-react";
import { createContext, useCallback, useContext, useId, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { ErrorMessage } from "@/components/error-message";
import { versionPurge, type PurgeTarget } from "@/components/package-parts";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { useDeleteVersion, useSetDeprecation } from "@/features/lifecycle";

export type VersionSubject = {
  id: number;
  name: string;
  repository: string;
  can_delete: boolean;
  can_deprecate: boolean;
};

export function Modal({ title, children }: { title: string; children: ReactNode }) {
  const titleId = useId();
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
        {children}
      </dialog>
    </div>
  );
}

function DeleteVersionDialog({
  subject,
  version,
  onClose,
  onDeleted,
}: {
  subject: VersionSubject;
  version: string;
  onClose: () => void;
  onDeleted?: () => void;
}) {
  const { t } = useTranslation();
  const del = useDeleteVersion();
  return (
    <Modal title={t("lifecycle.deleteTitle", { name: subject.name, version })}>
      <p className="text-sm">{t("lifecycle.deleteWarning")}</p>
      <ErrorMessage error={del.error} context={{ operation: "delete" }} />
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onClose}>
          {t("common.cancel")}
        </Button>
        <Button
          variant="destructive"
          disabled={del.isPending}
          onClick={() =>
            del.mutate(
              { id: subject.id, version },
              {
                onSuccess: () => {
                  onClose();
                  onDeleted?.();
                },
              },
            )
          }
        >
          <Trash2 />
          {t("lifecycle.deleteSubmit")}
        </Button>
      </div>
    </Modal>
  );
}

function DeprecateDialog({
  subject,
  version,
  onClose,
}: {
  subject: VersionSubject;
  version: string;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const set = useSetDeprecation();
  const [message, setMessage] = useState("");
  const ready = message.trim() !== "" && !set.isPending;
  return (
    <Modal title={t("lifecycle.deprecateTitle", { name: subject.name, version })}>
      <p className="text-sm text-muted-foreground">{t("lifecycle.deprecateHint")}</p>
      <form
        className="grid gap-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          if (!ready) return;
          set.mutate({ id: subject.id, version, message: message.trim() }, { onSuccess: onClose });
        }}
      >
        <label className="grid gap-1.5">
          <span className="text-sm font-medium">{t("lifecycle.deprecateMessage")}</span>
          <Textarea value={message} maxLength={1000} onChange={(e) => setMessage(e.target.value)} />
        </label>
        <ErrorMessage error={set.error} context={{ operation: "deprecate" }} />
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" disabled={!ready}>
            <Archive />
            {t("lifecycle.deprecateSubmit")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

const CloseMenu = createContext<() => void>(() => undefined);

export function MoreMenu({ label, children }: { label: string; children: ReactNode }) {
  const ref = useRef<HTMLDetailsElement>(null);
  const [open, setOpen] = useState(false);
  const close = useCallback(() => {
    ref.current?.removeAttribute("open");
    setOpen(false);
  }, []);
  return (
    <details
      ref={ref}
      className="relative inline-block text-left"
      onToggle={(e) => setOpen(e.currentTarget.open)}
    >
      <summary
        aria-label={label}
        title={label}
        className="flex size-9 cursor-pointer list-none items-center justify-center rounded-md hover:bg-accent [&::-webkit-details-marker]:hidden"
      >
        <Ellipsis className="size-4" />
      </summary>
      {open ? (
        <div
          role="menu"
          className="absolute right-0 z-20 mt-1 grid min-w-44 gap-1 rounded-md border bg-card p-1 shadow-md"
        >
          <CloseMenu.Provider value={close}>{children}</CloseMenu.Provider>
        </div>
      ) : null}
    </details>
  );
}

export function MenuItem({ onSelect, children }: { onSelect: () => void; children: ReactNode }) {
  const close = useContext(CloseMenu);
  return (
    <button
      type="button"
      role="menuitem"
      className="flex items-center gap-2 rounded-sm px-2 py-1.5 text-left text-sm text-destructive hover:bg-accent [&_svg]:size-4"
      onClick={() => {
        close();
        onSelect();
      }}
    >
      {children}
    </button>
  );
}

type Props = {
  subject: VersionSubject;
  version: string;
  deprecated: boolean;
  canPurge: boolean;
  onPurge: (target: PurgeTarget) => void;
  onDeleted?: () => void;
  compact?: boolean;
};

export function VersionActions({
  subject,
  version,
  deprecated,
  canPurge,
  onPurge,
  onDeleted,
  compact,
}: Props) {
  const { t } = useTranslation();
  const [dialog, setDialog] = useState<"delete" | "deprecate" | null>(null);
  const undeprecate = useSetDeprecation();
  const labels = {
    delete: t("lifecycle.delete", { name: subject.name, version }),
    deprecate: t("lifecycle.deprecate", { name: subject.name, version }),
    undeprecate: t("lifecycle.undeprecate", { name: subject.name, version }),
    more: t("lifecycle.more", { name: subject.name, version }),
  };
  const size = compact ? "icon" : "sm";
  return (
    <span className="inline-flex items-center gap-1">
      {subject.can_deprecate ? (
        deprecated ? (
          <Button
            variant={compact ? "ghost" : "outline"}
            size={size}
            aria-label={labels.undeprecate}
            title={labels.undeprecate}
            disabled={undeprecate.isPending}
            onClick={() => undeprecate.mutate({ id: subject.id, version, message: "" })}
          >
            <ArchiveRestore />
            {compact ? null : t("lifecycle.undeprecateShort")}
          </Button>
        ) : (
          <Button
            variant={compact ? "ghost" : "outline"}
            size={size}
            aria-label={labels.deprecate}
            title={labels.deprecate}
            onClick={() => setDialog("deprecate")}
          >
            <Archive />
            {compact ? null : t("lifecycle.deprecateShort")}
          </Button>
        )
      ) : null}
      {subject.can_delete ? (
        <Button
          variant={compact ? "ghost" : "outline"}
          size={size}
          aria-label={labels.delete}
          title={labels.delete}
          onClick={() => setDialog("delete")}
        >
          <Trash2 />
          {compact ? null : t("lifecycle.deleteShort")}
        </Button>
      ) : null}
      {canPurge ? (
        <MoreMenu label={labels.more}>
          <MenuItem onSelect={() => onPurge(versionPurge(t, subject.repository, subject.name, version))}>
            <Flame />
            {t("purge.action")}
          </MenuItem>
        </MoreMenu>
      ) : null}
      {undeprecate.error ? (
        <ErrorMessage error={undeprecate.error} context={{ operation: "deprecate" }} />
      ) : null}
      {dialog === "delete" ? (
        <DeleteVersionDialog
          subject={subject}
          version={version}
          onClose={() => setDialog(null)}
          onDeleted={onDeleted}
        />
      ) : null}
      {dialog === "deprecate" ? (
        <DeprecateDialog subject={subject} version={version} onClose={() => setDialog(null)} />
      ) : null}
    </span>
  );
}
