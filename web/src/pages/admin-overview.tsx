import { ExternalLink } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import type { Repository } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { Empty, Loading, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useAudit, useSystemOverview } from "@/features/admin";
import { useJobs } from "@/features/jobs";
import { useNamespaces } from "@/features/namespaces";
import { useRepositories } from "@/features/repositories";
import { formatBytes, formatDate } from "@/lib/utils";
import { useAuditLabels } from "@/pages/admin-audit";

export const GRAFANA_DASHBOARDS = ["overview", "repository", "storage", "jobs", "proxy"] as const;

const RECENT = 5;

type BucketUsage = { bucket: string; repositories: string[]; files: number; bytes: number };

export function bucketUsage(repos: Repository[]): BucketUsage[] {
  const byBucket = new Map<string, BucketUsage>();
  for (const r of repos) {
    if (r.type !== "hosted" || !r.stats || !r.bucket) continue;
    const u = byBucket.get(r.bucket) ?? { bucket: r.bucket, repositories: [], files: 0, bytes: 0 };
    u.repositories.push(r.name);
    u.files += r.stats.files;
    u.bytes += r.stats.bytes;
    byBucket.set(r.bucket, u);
  }
  return [...byBucket.values()].sort((a, b) => b.bytes - a.bytes || a.bucket.localeCompare(b.bucket));
}

function Section({ title, more, children }: { title: string; more?: ReactNode; children: ReactNode }) {
  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between">
        <CardTitle>{title}</CardTitle>
        {more}
      </CardHeader>
      <CardContent>{children}</CardContent>
    </Card>
  );
}

function MoreLink({ to }: { to: string }) {
  const { t } = useTranslation();
  return (
    <Link className="text-sm text-primary hover:underline" to={to}>
      {t("overview.viewAll")}
    </Link>
  );
}

function Service() {
  const { t } = useTranslation();
  const overview = useSystemOverview();
  const grafana = overview.data?.grafana_url;
  return (
    <Section title={t("overview.service")}>
      <ErrorMessage error={overview.error} />
      {overview.data ? (
        <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">{t("overview.version")}</dt>
          <dd className="font-mono">{overview.data.version}</dd>
          <dt className="text-muted-foreground">{t("overview.commit")}</dt>
          <dd className="font-mono">{overview.data.commit}</dd>
          <dt className="text-muted-foreground">{t("overview.replica")}</dt>
          <dd className="font-mono">{overview.data.replica}</dd>
          <dt className="text-muted-foreground">{t("overview.grafana")}</dt>
          <dd>
            {grafana ? (
              <span className="flex flex-wrap gap-x-4 gap-y-1">
                {GRAFANA_DASHBOARDS.map((d) => (
                  <a
                    key={d}
                    className="inline-flex items-center gap-1 text-primary hover:underline"
                    href={`${grafana}/d/packhouse-${d}`}
                    target="_blank"
                    rel="noreferrer"
                  >
                    {t(`overview.dashboards.${d}`)}
                    <ExternalLink className="size-3" />
                  </a>
                ))}
              </span>
            ) : (
              <span className="text-muted-foreground">{t("overview.grafanaUnset")}</span>
            )}
          </dd>
        </dl>
      ) : overview.isPending ? (
        <Loading />
      ) : null}
    </Section>
  );
}

function Storage() {
  const { t } = useTranslation();
  const repos = useRepositories();
  const usage = bucketUsage(repos.data ?? []);
  const hosted = (repos.data ?? []).some((r) => r.type === "hosted");
  return (
    <Section title={t("overview.storage")}>
      <ErrorMessage error={repos.error} />
      {repos.isPending ? (
        <Loading />
      ) : usage.length === 0 ? (
        <Empty>{hosted ? t("jobs.contentsPending") : t("overview.noHosted")}</Empty>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("overview.bucket")}</TableHead>
              <TableHead>{t("admin.repositories")}</TableHead>
              <TableHead className="text-right">{t("overview.files")}</TableHead>
              <TableHead className="text-right">{t("overview.size")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {usage.map((u) => (
              <TableRow key={u.bucket}>
                <TableCell className="font-mono text-xs">{u.bucket}</TableCell>
                <TableCell className="text-xs whitespace-normal">{u.repositories.join(", ")}</TableCell>
                <TableCell className="text-right">{u.files}</TableCell>
                <TableCell className="text-right">{formatBytes(u.bytes)}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </Section>
  );
}

function FailedJobs() {
  const { t, i18n } = useTranslation();
  const jobs = useJobs();
  const failed = (jobs.data ?? []).filter((j) => j.last_result === "failed");
  return (
    <Section title={t("overview.failedJobs")} more={<MoreLink to="/admin/jobs" />}>
      <ErrorMessage error={jobs.error} />
      {jobs.isPending ? (
        <Loading />
      ) : failed.length === 0 ? (
        <Empty>{t("overview.noFailedJobs")}</Empty>
      ) : (
        <ul className="grid gap-3 text-sm">
          {failed.map((j) => (
            <li key={j.name}>
              <span className="font-mono font-medium">{j.name}</span>
              {j.last_started_at ? (
                <span className="ml-2 text-xs text-muted-foreground">
                  {formatDate(j.last_started_at, i18n.language)}
                </span>
              ) : null}
              {j.last_error ? <span className="block text-xs text-destructive">{j.last_error}</span> : null}
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

function FailedAudit() {
  const { t, i18n } = useTranslation();
  const audit = useAudit({ result: "failure" }, RECENT);
  const labels = useAuditLabels();
  const items = audit.data?.pages[0]?.items ?? [];
  return (
    <Section title={t("overview.failedAudit")} more={<MoreLink to="/admin/audit?result=failure" />}>
      <ErrorMessage error={audit.error} />
      {audit.isPending ? (
        <Loading />
      ) : items.length === 0 ? (
        <Empty>{t("overview.noFailedAudit")}</Empty>
      ) : (
        <ul className="grid gap-2 text-sm">
          {items.map((e, i) => (
            <li key={`${e.occurred_at}-${i}`} className="flex flex-wrap items-baseline gap-x-2">
              <span className="text-xs text-muted-foreground">
                {formatDate(e.occurred_at, i18n.language)}
              </span>
              <span className="font-medium">{labels.action(e.action)}</span>
              <span className="text-muted-foreground">{e.actor}</span>
              {e.repository ? <span className="font-mono text-xs">{e.repository}</span> : null}
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

function PendingNamespaces() {
  const { t } = useTranslation();
  const pending = useNamespaces("pending");
  const items = pending.data ?? [];
  return (
    <Section
      title={t("overview.pendingNamespaces")}
      more={
        <span className="flex items-center gap-3">
          {items.length ? <Badge>{items.length}</Badge> : null}
          <MoreLink to="/namespaces" />
        </span>
      }
    >
      <ErrorMessage error={pending.error} />
      {pending.isPending ? (
        <Loading />
      ) : items.length === 0 ? (
        <Empty>{t("overview.noPendingNamespaces")}</Empty>
      ) : (
        <ul className="grid gap-2 text-sm">
          {items.slice(0, RECENT).map((n) => (
            <li key={n.id} className="flex flex-wrap items-baseline gap-x-2">
              <Badge variant="outline">{n.format}</Badge>
              <span className="font-mono">{n.prefix}</span>
              <span className="text-xs text-muted-foreground">
                {t("overview.requestedBy", { user: n.requested_by, group: n.owner_group })}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

export function AdminOverviewPage() {
  const { t } = useTranslation();
  return (
    <div>
      <PageHeader title={t("overview.title")} description={t("overview.description")} />
      <div className="grid gap-6 lg:grid-cols-2">
        <Service />
        <Storage />
        <FailedJobs />
        <FailedAudit />
        <PendingNamespaces />
      </div>
    </div>
  );
}
