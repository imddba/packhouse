import type { TFunction } from "i18next";
import { ExternalLink, Flame, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import type { Asset, Schemas } from "@/api/client";
import { CopyButton } from "@/components/copy-button";
import { ErrorMessage } from "@/components/error-message";
import type { Confirmation } from "@/components/purge-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { TableCell, TableRow } from "@/components/ui/table";
import { externalUrl, useDeleteAsset } from "@/features/components";
import type { PurgeRequest } from "@/features/purge";
import { cn, fileName, formatBytes, formatDate } from "@/lib/utils";

export type PurgeTarget = {
  title: string;
  request: Omit<PurgeRequest, "reason" | "deny">;
  confirmations: Confirmation[];
};

type VersionDetails = Schemas["VersionDetails"];
type VersionNotice = Schemas["VersionNotice"];

export function AssetRow({
  asset,
  canDelete,
  onPurge,
}: {
  asset: Asset;
  canDelete: boolean;
  onPurge?: (target: PurgeTarget) => void;
}) {
  const { t, i18n } = useTranslation();
  const del = useDeleteAsset();
  return (
    <TableRow>
      <TableCell>
        <a
          className="text-primary hover:underline"
          href={asset.download_url ?? `/repository/${asset.repository}/${asset.path}`}
        >
          {fileName(asset.path)}
        </a>
      </TableCell>
      <TableCell className="text-right tabular-nums">{formatBytes(asset.size)}</TableCell>
      <TableCell>
        <span className="flex items-center gap-1 font-mono text-xs" title={asset.sha256}>
          {asset.sha256.slice(0, 12)}…
          <CopyButton value={asset.sha256} />
        </span>
      </TableCell>
      <TableCell className="tabular-nums">{asset.download_count}</TableCell>
      <TableCell className="text-muted-foreground">
        {asset.uploaded_by} · {formatDate(asset.created_at, i18n.language)}
      </TableCell>
      <TableCell className="text-right">
        {canDelete ? (
          <Button
            variant="ghost"
            size="icon"
            aria-label={t("component.delete", { name: fileName(asset.path) })}
            disabled={del.isPending}
            onClick={() => {
              if (window.confirm(t("component.confirmDelete", { name: fileName(asset.path) }))) {
                del.mutate({ repository: asset.repository, id: asset.id });
              }
            }}
          >
            <Trash2 />
          </Button>
        ) : null}
        {onPurge ? (
          <Button
            variant="ghost"
            size="icon"
            aria-label={t("purge.file", { name: fileName(asset.path) })}
            onClick={() =>
              onPurge({
                title: t("purge.fileTitle", { name: fileName(asset.path) }),
                request: { repository: asset.repository, target: "file", path: asset.path },
                confirmations: [{ label: t("purge.path"), expected: asset.path }],
              })
            }
          >
            <Flame className="text-destructive" />
          </Button>
        ) : null}
        {del.error ? <ErrorMessage error={del.error} context={{ operation: "delete" }} /> : null}
      </TableCell>
    </TableRow>
  );
}

export function versionPurge(t: TFunction, repository: string, name: string, version: string): PurgeTarget {
  return {
    title: t("purge.versionTitle", { name, version }),
    request: { repository, target: "version", package: name, version },
    confirmations: [
      { label: t("purge.packageName"), expected: name },
      { label: t("purge.version"), expected: version },
    ],
  };
}

export function VersionBadges({
  status,
  prerelease,
  notice,
}: {
  status: string;
  prerelease: boolean;
  notice?: VersionNotice;
}) {
  const { t } = useTranslation();
  return (
    <>
      {prerelease ? <Badge variant="outline">{t("component.prerelease")}</Badge> : null}
      {status !== "normal" && notice?.kind !== status ? (
        <Badge variant="outline">{t(`component.status.${status}`, { defaultValue: status })}</Badge>
      ) : null}
      {notice ? (
        <Badge variant="destructive" title={notice.message}>
          {t(`component.notice.${notice.kind}`, { defaultValue: t("component.notice.other") })}
        </Badge>
      ) : null}
    </>
  );
}

export function NoticeBanner({ notice }: { notice?: VersionNotice }) {
  const { t } = useTranslation();
  if (!notice) return null;
  return (
    <div
      role="alert"
      className="rounded-lg border border-amber-500/40 bg-amber-50 px-4 py-3 text-sm text-amber-900"
    >
      <p className="font-medium">
        {t(`component.notice.${notice.kind}`, { defaultValue: t("component.notice.other") })}
      </p>
      {notice.message ? <p className="mt-1 whitespace-pre-wrap">{notice.message}</p> : null}
    </div>
  );
}

function ExternalAnchor({ href, children }: { href: string; children: ReactNode }) {
  return (
    <a
      className="inline-flex items-center gap-1 break-all text-primary hover:underline"
      href={href}
      target="_blank"
      rel="noopener noreferrer nofollow"
    >
      {children}
      <ExternalLink className="size-3 shrink-0" />
    </a>
  );
}

export function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid gap-0.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  );
}

export function MetadataCard({ details, children }: { details?: VersionDetails; children?: ReactNode }) {
  const { t } = useTranslation();
  const homepage = externalUrl(details?.homepage);
  const source = externalUrl(details?.repository_url);
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("component.about")}</CardTitle>
      </CardHeader>
      <CardContent>
        <dl className="grid gap-3">
          {children}
          {details?.authors?.length ? (
            <Fact label={t("component.authors", { count: details.authors.length })}>
              <ul className="grid gap-0.5 break-words">
                {details.authors.map((a) => (
                  <li key={a}>{a}</li>
                ))}
              </ul>
            </Fact>
          ) : null}
          {details?.keywords?.length ? (
            <Fact label={t("component.keywords")}>
              <span className="flex flex-wrap gap-1">
                {details.keywords.map((k) => (
                  <Link key={k} to={`/search?q=${encodeURIComponent(k)}`}>
                    <Badge variant="outline" className="hover:bg-accent">
                      {k}
                    </Badge>
                  </Link>
                ))}
              </span>
            </Fact>
          ) : null}
          {details?.license ? <Fact label={t("component.license")}>{details.license}</Fact> : null}
          {homepage ? (
            <Fact label={t("component.homepage")}>
              <ExternalAnchor href={homepage}>{homepage}</ExternalAnchor>
            </Fact>
          ) : null}
          {source ? (
            <Fact label={t("component.source")}>
              <ExternalAnchor href={source}>{source}</ExternalAnchor>
            </Fact>
          ) : null}
        </dl>
      </CardContent>
    </Card>
  );
}

export function DependenciesCard({ dependencies }: { dependencies: VersionDetails["dependencies"] }) {
  const { t } = useTranslation();
  if (dependencies.length === 0) return null;
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("component.dependencies", { count: dependencies.length })}</CardTitle>
      </CardHeader>
      <CardContent>
        <ul className="grid gap-1 text-sm">
          {dependencies.map((d) => (
            <li key={`${d.name}|${d.scope ?? ""}`} className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-xs break-all">{d.name}</span>
              {d.version ? (
                <span className="font-mono text-xs text-muted-foreground">{d.version}</span>
              ) : null}
              {d.scope ? <Badge variant="outline">{d.scope}</Badge> : null}
            </li>
          ))}
        </ul>
      </CardContent>
    </Card>
  );
}

export function sideColumn(belowUsage: boolean): string {
  return cn(
    "grid min-w-0 content-start gap-6 lg:col-start-2",
    belowUsage ? "lg:row-start-2" : "lg:row-span-2 lg:row-start-1",
  );
}
