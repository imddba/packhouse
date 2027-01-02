import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";

import type { Schemas } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { GuideLink } from "@/components/guide";
import {
  DependenciesCard,
  Fact,
  MetadataCard,
  NoticeBanner,
  sideColumn,
  VersionBadges,
  type PurgeTarget,
} from "@/components/package-parts";
import { Empty, Loading, PageHeader } from "@/components/page";
import { PurgeDialog } from "@/components/purge-dialog";
import { Readme } from "@/components/readme";
import { RecycleBinTable } from "@/components/recycle-bin";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { UsageSnippets } from "@/components/usage-snippets";
import { VersionActions } from "@/components/version-actions";
import { useComponent, useComponentVersions } from "@/features/components";
import { groupRecycleBin, useRecycleBin } from "@/features/lifecycle";
import type { PurgeResult } from "@/features/purge";
import { useRepository } from "@/features/repositories";
import { formatOf } from "@/formats";
import { formatBytes, formatDate } from "@/lib/utils";

type ComponentDetail = Schemas["ComponentDetail"];

export function versionPath(id: number, version: string): string {
  return `/components/${id}/versions/${encodeURIComponent(version)}`;
}

export function PurgedFiles({ result }: { result: PurgeResult }) {
  const { t } = useTranslation();
  return (
    <Alert variant="success">
      {t("purge.done", { count: result.files.length })}
      <ul className="mt-2 font-mono text-xs">
        {result.files.map((f) => (
          <li key={f.path}>
            {f.path} {f.sha256}
          </li>
        ))}
      </ul>
    </Alert>
  );
}

export function CachedNotice({ data }: { data: ComponentDetail }) {
  const { t } = useTranslation();
  if (!data.cached) return null;
  return (
    <Alert>
      {t("component.cachedFrom")}{" "}
      {data.upstream_url ? <span className="font-mono text-xs break-all">{data.upstream_url}</span> : null}{" "}
      {t("component.cachedPurge")}{" "}
      <Link className="underline" to={`/repositories/${encodeURIComponent(data.repository)}`}>
        {t("search.browseRepository", { name: data.repository })}
      </Link>
    </Alert>
  );
}

export function ComponentHeader({ data, title }: { data: ComponentDetail; title?: string }) {
  const { t } = useTranslation();
  return (
    <PageHeader
      title={title ?? data.name}
      actions={<GuideLink format={data.format} section="install" />}
      description={
        <span className="flex flex-wrap items-center gap-2">
          <Badge variant="secondary">{data.format}</Badge>
          {data.cached ? <Badge variant="outline">{t("search.cached")}</Badge> : null}
          <Link
            className="text-primary hover:underline"
            to={`/repositories/${encodeURIComponent(data.repository)}`}
          >
            {data.repository}
          </Link>
          {title ? (
            <Link className="text-primary hover:underline" to={`/components/${data.id}`}>
              {data.name}
            </Link>
          ) : null}
        </span>
      }
    />
  );
}

function VersionList({
  data,
  canPurge,
  onPurge,
}: {
  data: ComponentDetail;
  canPurge: boolean;
  onPurge: (target: PurgeTarget) => void;
}) {
  const { t, i18n } = useTranslation();
  const versions = useComponentVersions(data.id);
  const items = versions.data?.pages.flatMap((p) => p.items) ?? [];
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("component.versions", { count: data.version_count })}</CardTitle>
      </CardHeader>
      <CardContent>
        <ErrorMessage error={versions.error} />
        {versions.isPending ? (
          <Loading />
        ) : items.length === 0 ? (
          <Empty>{t("component.noVersions")}</Empty>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("component.version")}</TableHead>
                <TableHead>{t("component.published")}</TableHead>
                <TableHead className="text-right">{t("component.files")}</TableHead>
                <TableHead className="text-right">{t("browse.size")}</TableHead>
                <TableHead className="text-right">{t("component.downloads")}</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((v) => (
                <TableRow key={v.version}>
                  <TableCell>
                    <span className="flex flex-wrap items-center gap-2">
                      <Link
                        className="font-mono text-primary hover:underline"
                        to={versionPath(data.id, v.version)}
                      >
                        {v.version}
                      </Link>
                      {v.tags.map((tag) => (
                        <Badge key={tag} variant="secondary">
                          {tag}
                        </Badge>
                      ))}
                      <VersionBadges status={v.status} prerelease={v.prerelease} notice={v.notice} />
                    </span>
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {v.published_by} · {formatDate(v.published_at, i18n.language)}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{v.file_count}</TableCell>
                  <TableCell className="text-right tabular-nums">{formatBytes(v.size)}</TableCell>
                  <TableCell className="text-right tabular-nums">{v.download_count}</TableCell>
                  <TableCell className="text-right whitespace-nowrap">
                    <VersionActions
                      compact
                      subject={data}
                      version={v.version}
                      deprecated={v.status === "deprecated"}
                      canPurge={canPurge}
                      onPurge={onPurge}
                    />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {versions.hasNextPage ? (
          <div className="mt-3 text-center">
            <Button
              variant="outline"
              onClick={() => versions.fetchNextPage()}
              disabled={versions.isFetchingNextPage}
            >
              {t("common.loadMore")}
            </Button>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function DeletedVersions({
  data,
  onPurge,
}: {
  data: ComponentDetail;
  onPurge: (target: PurgeTarget) => void;
}) {
  const { t } = useTranslation();
  const bin = useRecycleBin({ component: data.id }, data.can_delete);
  const groups = groupRecycleBin(bin.data?.pages.flatMap((p) => p.items) ?? []);
  if (!data.can_delete || (groups.length === 0 && !bin.error)) return null;
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("lifecycle.deletedVersions", { count: groups.length })}</CardTitle>
      </CardHeader>
      <CardContent className="grid gap-3">
        <p className="text-sm text-muted-foreground">{t("lifecycle.deletedHint")}</p>
        <ErrorMessage error={bin.error} />
        {groups.length > 0 ? <RecycleBinTable groups={groups} showPackage={false} onPurge={onPurge} /> : null}
        {bin.hasNextPage ? (
          <Button variant="outline" onClick={() => bin.fetchNextPage()} disabled={bin.isFetchingNextPage}>
            {t("common.loadMore")}
          </Button>
        ) : null}
      </CardContent>
    </Card>
  );
}

function Tags({ data }: { data: ComponentDetail }) {
  const { t } = useTranslation();
  const entries = Object.entries(data.tags).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return null;
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("component.tags")}</CardTitle>
      </CardHeader>
      <CardContent>
        <ul className="grid gap-1 text-sm">
          {entries.map(([tag, version]) => (
            <li key={tag} className="flex items-center justify-between gap-2">
              <Badge variant="secondary">{tag}</Badge>
              <Link
                className="font-mono text-xs text-primary hover:underline"
                to={versionPath(data.id, version)}
              >
                {version}
              </Link>
            </li>
          ))}
        </ul>
      </CardContent>
    </Card>
  );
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
  const canPurge = !!repo.data?.can_admin && !data.cached;
  const details = data.details;
  const snippets = data.latest_version
    ? (formatOf(data.format).usageSnippets?.(data.name, data.latest_version) ?? [])
    : [];
  const deprecated = details?.deprecated
    ? { kind: "deprecated" as const, message: details.deprecated }
    : undefined;
  return (
    <div className="grid gap-6">
      <ComponentHeader data={data} />
      {details?.description ? <p className="-mt-4 text-sm">{details.description}</p> : null}
      <CachedNotice data={data} />
      <NoticeBanner notice={deprecated} />
      {purged ? <PurgedFiles result={purged} /> : null}
      {target ? (
        <PurgeDialog
          title={target.title}
          request={target.request}
          confirmations={target.confirmations}
          onClose={() => setTarget(null)}
          onPurged={setPurged}
        />
      ) : null}
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_20rem] lg:grid-rows-[auto_1fr]">
        {snippets.length > 0 ? (
          <Card className="min-w-0 lg:col-start-2 lg:row-start-1">
            <CardHeader>
              <CardTitle>{t("component.usage")}</CardTitle>
            </CardHeader>
            <CardContent>
              <UsageSnippets snippets={snippets} />
            </CardContent>
          </Card>
        ) : null}
        <div className="grid min-w-0 content-start gap-6 lg:col-start-1 lg:row-span-2 lg:row-start-1">
          {details?.readme_html ? (
            <Card>
              <CardHeader>
                <CardTitle>{t("component.readme", { version: data.latest_version })}</CardTitle>
              </CardHeader>
              <CardContent>
                <Readme html={details.readme_html} truncated={details.readme_truncated} />
              </CardContent>
            </Card>
          ) : null}
          <VersionList data={data} canPurge={canPurge} onPurge={setTarget} />
          <DeletedVersions data={data} onPurge={setTarget} />
        </div>
        <div className={sideColumn(snippets.length > 0)}>
          <MetadataCard details={details}>
            {data.latest_version ? (
              <Fact label={t("component.latest")}>
                <Link
                  className="font-mono text-primary hover:underline"
                  to={versionPath(data.id, data.latest_version)}
                >
                  {data.latest_version}
                </Link>
              </Fact>
            ) : null}
            <Fact label={t("component.totalDownloads")}>
              <span className="tabular-nums">{data.download_count}</span>
            </Fact>
            {data.last_downloaded_at ? (
              <Fact label={t("component.lastDownloaded")}>
                {formatDate(data.last_downloaded_at, i18n.language)}
              </Fact>
            ) : null}
            <Fact label={t("search.updated")}>{formatDate(data.updated_at, i18n.language)}</Fact>
          </MetadataCard>
          <Tags data={data} />
          {details ? <DependenciesCard dependencies={details.dependencies} /> : null}
        </div>
      </div>
    </div>
  );
}
