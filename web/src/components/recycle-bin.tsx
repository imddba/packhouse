import { ArchiveRestore, Flame } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { versionPurge, type PurgeTarget } from "@/components/package-parts";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { MenuItem, MoreMenu } from "@/components/version-actions";
import { useRestoreFiles, useRestoreVersion, type RecycleBinGroup } from "@/features/lifecycle";
import { fileName, formatBytes, formatDate } from "@/lib/utils";

function groupLabel(g: RecycleBinGroup): string {
  return g.version ?? fileName(g.entries[0]?.path ?? "");
}

export function groupPurge(t: ReturnType<typeof useTranslation>["t"], g: RecycleBinGroup): PurgeTarget {
  if (g.package && g.version) return versionPurge(t, g.repository, g.package, g.version);
  const path = g.entries[0]?.path ?? "";
  return {
    title: t("purge.fileTitle", { name: fileName(path) }),
    request: { repository: g.repository, target: "file", path },
    confirmations: [{ label: t("purge.path"), expected: path }],
  };
}

function RestoreButton({ group }: { group: RecycleBinGroup }) {
  const { t } = useTranslation();
  const restoreVersion = useRestoreVersion();
  const restoreFiles = useRestoreFiles();
  const pending = restoreVersion.isPending || restoreFiles.isPending;
  const name = group.package ? `${group.package} ${groupLabel(group)}` : groupLabel(group);
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        aria-label={t("recycleBin.restore", { name })}
        disabled={pending}
        onClick={() => {
          if (group.componentId && group.version) {
            restoreVersion.mutate({ id: group.componentId, version: group.version });
          } else {
            restoreFiles.mutate(group.entries);
          }
        }}
      >
        <ArchiveRestore />
        {t("recycleBin.restoreShort")}
      </Button>
      <ErrorMessage error={restoreVersion.error ?? restoreFiles.error} context={{ operation: "restore" }} />
    </>
  );
}

export function RecycleBinTable({
  groups,
  showPackage,
  onPurge,
}: {
  groups: RecycleBinGroup[];
  showPackage: boolean;
  onPurge: (target: PurgeTarget) => void;
}) {
  const { t, i18n } = useTranslation();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          {showPackage ? <TableHead>{t("recycleBin.package")}</TableHead> : null}
          <TableHead>{t("recycleBin.item")}</TableHead>
          <TableHead className="text-right">{t("browse.size")}</TableHead>
          <TableHead>{t("recycleBin.deletedBy")}</TableHead>
          <TableHead>{t("recycleBin.deletedAt")}</TableHead>
          <TableHead>{t("recycleBin.expiresAt")}</TableHead>
          <TableHead />
        </TableRow>
      </TableHeader>
      <TableBody>
        {groups.map((g) => (
          <TableRow key={g.key}>
            {showPackage ? (
              <TableCell>
                <span className="grid gap-0.5">
                  {g.package && g.componentId ? (
                    <Link className="text-primary hover:underline" to={`/components/${g.componentId}`}>
                      {g.package}
                    </Link>
                  ) : (
                    <span className="text-muted-foreground">{t("recycleBin.noPackage")}</span>
                  )}
                  <span className="text-xs text-muted-foreground">{g.repository}</span>
                </span>
              </TableCell>
            ) : null}
            <TableCell>
              <span className="grid gap-0.5">
                <span className="font-mono">{groupLabel(g)}</span>
                <span className="text-xs text-muted-foreground">
                  {g.version
                    ? t("recycleBin.files", { count: g.entries.length })
                    : (g.entries[0]?.path ?? "")}
                </span>
              </span>
            </TableCell>
            <TableCell className="text-right tabular-nums">{formatBytes(g.size)}</TableCell>
            <TableCell>{g.deletedBy || t("recycleBin.unknownUser")}</TableCell>
            <TableCell className="text-muted-foreground">{formatDate(g.deletedAt, i18n.language)}</TableCell>
            <TableCell className="text-muted-foreground">{formatDate(g.expiresAt, i18n.language)}</TableCell>
            <TableCell className="text-right">
              <span className="inline-flex items-center gap-1">
                <RestoreButton group={g} />
                {g.canPurge ? (
                  <MoreMenu label={t("recycleBin.more", { name: groupLabel(g) })}>
                    <MenuItem onSelect={() => onPurge(groupPurge(t, g))}>
                      <Flame />
                      {t("purge.action")}
                    </MenuItem>
                  </MoreMenu>
                ) : null}
              </span>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
