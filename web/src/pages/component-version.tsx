import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import {
  AssetRow,
  DependenciesCard,
  Fact,
  MetadataCard,
  NoticeBanner,
  sideColumn,
  VersionBadges,
  type PurgeTarget,
} from "@/components/package-parts";
import { Loading } from "@/components/page";
import { PurgeDialog } from "@/components/purge-dialog";
import { Readme } from "@/components/readme";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { UsageSnippets } from "@/components/usage-snippets";
import { VersionActions } from "@/components/version-actions";
import { useComponent, useComponentVersion } from "@/features/components";
import type { PurgeResult } from "@/features/purge";
import { useRepository } from "@/features/repositories";
import { formatOf } from "@/formats";
import { formatBytes, formatDate } from "@/lib/utils";
import { CachedNotice, ComponentHeader, PurgedFiles } from "@/pages/component";

export function ComponentVersionPage() {
  const { t, i18n } = useTranslation();
  const { id = "", version = "" } = useParams();
  const navigate = useNavigate();
  const component = useComponent(Number(id));
  const detail = useComponentVersion(Number(id), version);
  const repo = useRepository(component.data?.repository ?? "", !!component.data);
  const [target, setTarget] = useState<PurgeTarget | null>(null);
  const [purged, setPurged] = useState<PurgeResult | null>(null);
  if (component.isPending || detail.isPending) return <Loading />;
  if (!component.data) return <ErrorMessage error={component.error} />;
  const data = component.data;
  if (!detail.data) {
    return (
      <div className="grid gap-6">
        <ComponentHeader data={data} title={`${data.name} ${version}`} />
        <ErrorMessage error={detail.error} />
      </div>
    );
  }
  const v = detail.data;
  const onPurge = repo.data?.can_admin && !data.cached ? setTarget : undefined;
  const snippets = formatOf(data.format).usageSnippets?.(data.name, v.version) ?? [];
  return (
    <div className="grid gap-6">
      <ComponentHeader data={data} title={`${data.name} ${v.version}`} />
      <div className="-mt-4 flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
        {v.tags.map((tag) => (
          <Badge key={tag} variant="secondary">
            {tag}
          </Badge>
        ))}
        <VersionBadges status={v.status} prerelease={v.prerelease} notice={v.notice} />
        <span>
          {t("component.publishedBy", {
            user: v.published_by,
            date: formatDate(v.published_at, i18n.language),
          })}
        </span>
        <div className="ml-auto flex items-center gap-2">
          <VersionActions
            subject={data}
            version={v.version}
            deprecated={v.status === "deprecated"}
            canPurge={!!repo.data?.can_admin && !data.cached}
            onPurge={setTarget}
            onDeleted={() => navigate(`/components/${data.id}`)}
          />
        </div>
      </div>
      {v.details.description ? <p className="text-sm">{v.details.description}</p> : null}
      <CachedNotice data={data} />
      <NoticeBanner notice={v.notice} />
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
          <Card>
            <CardHeader>
              <CardTitle>{t("component.filesOf", { count: v.file_count })}</CardTitle>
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
                    <AssetRow key={a.id} asset={a} canDelete={v.can_delete} onPurge={onPurge} />
                  ))}
                </TableBody>
              </Table>
              {v.more_assets ? (
                <p className="mt-3 text-sm text-muted-foreground">
                  {t("component.moreFiles")}{" "}
                  <Link
                    className="text-primary hover:underline"
                    to={`/repositories/${encodeURIComponent(data.repository)}`}
                  >
                    {data.repository}
                  </Link>
                </p>
              ) : null}
            </CardContent>
          </Card>
          {v.details.readme_html ? (
            <Card>
              <CardHeader>
                <CardTitle>{t("component.readme", { version: v.version })}</CardTitle>
              </CardHeader>
              <CardContent>
                <Readme html={v.details.readme_html} truncated={v.details.readme_truncated} />
              </CardContent>
            </Card>
          ) : null}
        </div>
        <div className={sideColumn(snippets.length > 0)}>
          <MetadataCard details={v.details}>
            <Fact label={t("component.size")}>{formatBytes(v.size)}</Fact>
            <Fact label={t("component.downloads")}>
              <span className="tabular-nums">{v.download_count}</span>
            </Fact>
          </MetadataCard>
          <DependenciesCard dependencies={v.details.dependencies} />
        </div>
      </div>
    </div>
  );
}
