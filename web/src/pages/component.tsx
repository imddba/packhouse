import { Flame, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";

import type { Asset } from "@/api/client";
import { CodeBlock, CopyButton } from "@/components/copy-button";
import { ErrorMessage } from "@/components/error-message";
import { Loading, PageHeader } from "@/components/page";
import { PurgeDialog, type Confirmation } from "@/components/purge-dialog";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useComponent, useDeleteAsset } from "@/features/components";
import { goGetSnippet } from "@/features/gomod";
import { dependencySnippet, fileName, splitCoordinates } from "@/features/maven";
import type { PurgeRequest, PurgeResult } from "@/features/purge";
import { useRepository } from "@/features/repositories";
import { formatBytes, formatDate } from "@/lib/utils";

type PurgeTarget = {
  title: string;
  request: Omit<PurgeRequest, "reason" | "deny">;
  confirmations: Confirmation[];
};

function AssetRow({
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
        {del.error ? <ErrorMessage error={del.error} /> : null}
      </TableCell>
    </TableRow>
  );
}

function usageSnippet(format: string, name: string, version: string): string {
  if (format === "go") return goGetSnippet(name, version);
  const { groupId, artifactId } = splitCoordinates(name);
  return dependencySnippet(groupId, artifactId, version);
}

export function ComponentPage() {
  const { t, i18n } = useTranslation();
  const { id = "" } = useParams();
  const { data, isPending, error } = useComponent(Number(id));
  const repo = useRepository(data?.repository ?? "", !!data);
  const [target, setTarget] = useState<PurgeTarget | null>(null);
  const [purged, setPurged] = useState<PurgeResult | null>(null);
  if (isPending) return <Loading />;
  if (!data) return <ErrorMessage error={error} />;
  const onPurge = repo.data?.can_admin ? setTarget : undefined;
  return (
    <div className="grid gap-6">
      <PageHeader
        title={data.name}
        description={
          <span className="flex items-center gap-2">
            <Badge variant="secondary">{data.format}</Badge>
            <Link
              className="text-primary hover:underline"
              to={`/repositories/${encodeURIComponent(data.repository)}`}
            >
              {data.repository}
            </Link>
          </span>
        }
      />
      {purged ? (
        <Alert variant="success">
          {t("purge.done", { count: purged.files.length })}
          <ul className="mt-2 font-mono text-xs">
            {purged.files.map((f) => (
              <li key={f.path}>
                {f.path} {f.sha256}
              </li>
            ))}
          </ul>
        </Alert>
      ) : null}
      {target ? (
        <PurgeDialog
          title={target.title}
          request={target.request}
          confirmations={target.confirmations}
          onClose={() => setTarget(null)}
          onPurged={setPurged}
        />
      ) : null}
      {data.latest_version ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("component.usage")}</CardTitle>
          </CardHeader>
          <CardContent>
            <CodeBlock code={usageSnippet(data.format, data.name, data.latest_version)} />
          </CardContent>
        </Card>
      ) : null}
      {data.versions.map((v) => (
        <Card key={v.version}>
          <CardHeader className="flex-row flex-wrap items-center gap-3">
            <CardTitle className="font-mono">{v.version}</CardTitle>
            {v.status !== "normal" ? <Badge variant="outline">{v.status}</Badge> : null}
            <span className="text-sm text-muted-foreground">
              {t("component.publishedBy", {
                user: v.published_by,
                date: formatDate(v.published_at, i18n.language),
              })}
            </span>
            {onPurge ? (
              <Button
                className="ml-auto"
                variant="outline"
                size="sm"
                onClick={() =>
                  onPurge({
                    title: t("purge.versionTitle", { name: data.name, version: v.version }),
                    request: {
                      repository: data.repository,
                      target: "version",
                      package: data.name,
                      version: v.version,
                    },
                    confirmations: [
                      { label: t("purge.packageName"), expected: data.name },
                      { label: t("purge.version"), expected: v.version },
                    ],
                  })
                }
              >
                <Flame className="text-destructive" />
                {t("purge.action")}
              </Button>
            ) : null}
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("component.file")}</TableHead>
                  <TableHead className="text-right">{t("browse.size")}</TableHead>
                  <TableHead>SHA-256</TableHead>
                  <TableHead>{t("component.downloads")}</TableHead>
                  <TableHead>{t("component.uploaded")}</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {v.assets.map((a) => (
                  <AssetRow key={a.id} asset={a} canDelete={data.can_delete} onPurge={onPurge} />
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      ))}
    </div>
  );
}
