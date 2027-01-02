import { Play, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Label, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import {
  REINDEX_JOB,
  useDeleteOrphans,
  useJobs,
  useOrphanReport,
  useReindex,
  useRunJob,
  type Job,
} from "@/features/jobs";
import { useRepositories } from "@/features/repositories";
import { scheduleText } from "@/lib/job-timing";
import { formatBytes, formatDate } from "@/lib/utils";

const KNOWN_JOBS = new Set([
  "recycle",
  "pending_uploads",
  "cleanup_policies",
  "audit_partitions",
  "metadata_export",
  "reindex",
  "orphan_scan",
  "data_scrub",
  "repository_stats",
  "latest_versions",
  "cleanup_preview",
]);

const ORPHAN_ROWS = 100;

function JobStatus({ job }: { job: Job }) {
  const { t } = useTranslation();
  if (job.running) return <Badge>{t("jobs.running")}</Badge>;
  if (job.requested_at) return <Badge variant="outline">{t("jobs.requested")}</Badge>;
  if (!job.last_result) return <Badge variant="outline">{t("jobs.neverRun")}</Badge>;
  return (
    <Badge
      variant={
        job.last_result === "failed" ? "destructive" : job.last_result === "stopped" ? "outline" : "secondary"
      }
    >
      {t(`jobs.results.${job.last_result}`)}
    </Badge>
  );
}

function JobsTable() {
  const { t, i18n } = useTranslation();
  const jobs = useJobs();
  const run = useRunJob();
  return (
    <Card className="py-2">
      <CardContent className="px-2">
        <ErrorMessage error={jobs.error ?? run.error} />
        {jobs.isPending ? (
          <Loading />
        ) : !jobs.data?.length ? (
          <Empty>{t("jobs.empty")}</Empty>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("jobs.job")}</TableHead>
                <TableHead>{t("jobs.schedule")}</TableHead>
                <TableHead>{t("admin.status")}</TableHead>
                <TableHead>{t("jobs.lastRun")}</TableHead>
                <TableHead>{t("jobs.nextRun")}</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {jobs.data.map((j) => (
                <TableRow key={j.name}>
                  <TableCell>
                    <span className="font-medium">
                      {KNOWN_JOBS.has(j.name) ? t(`jobs.names.${j.name}`) : j.name}
                    </span>
                    <span className="block font-mono text-xs text-muted-foreground">{j.name}</span>
                  </TableCell>
                  <TableCell className="text-xs" title={j.schedule}>
                    {scheduleText(t, j, i18n.language)}
                  </TableCell>
                  <TableCell>
                    <JobStatus job={j} />
                    {j.running && j.owner ? (
                      <span className="block text-xs text-muted-foreground">{j.owner}</span>
                    ) : null}
                  </TableCell>
                  <TableCell className="text-xs">
                    {j.last_started_at ? (
                      <>
                        <span className="block">{formatDate(j.last_started_at, i18n.language)}</span>
                        <span className="block text-muted-foreground">
                          {t("jobs.duration", { seconds: (j.last_duration_ms / 1000).toFixed(1) })}
                        </span>
                        <span className="mt-1 flex flex-wrap gap-1">
                          {Object.entries(j.last_summary).map(([k, v]) => (
                            <Badge key={k} variant="outline" className="font-mono">
                              {k}: {v}
                            </Badge>
                          ))}
                        </span>
                        {j.last_error ? (
                          <span className="mt-1 block text-destructive">{j.last_error}</span>
                        ) : null}
                        {j.last_report ? (
                          <span className="mt-1 block font-mono text-muted-foreground">{j.last_report}</span>
                        ) : null}
                      </>
                    ) : (
                      "-"
                    )}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {j.next_run_at ? formatDate(j.next_run_at, i18n.language) : t("jobs.onDemand")}
                  </TableCell>
                  <TableCell className="text-right">
                    {j.name === REINDEX_JOB ? null : (
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={j.running || run.isPending}
                        aria-label={t("jobs.runNamed", { name: j.name })}
                        onClick={() => run.mutate(j.name)}
                      >
                        <Play />
                        {t("jobs.run")}
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

function ReindexCard() {
  const { t } = useTranslation();
  const repos = useRepositories();
  const reindex = useReindex();
  const [selected, setSelected] = useState<string[]>([]);
  const [format, setFormat] = useState("");
  const [restore, setRestore] = useState(true);
  const hosted = repos.data?.filter((r) => r.type === "hosted" || r.type === "proxy") ?? [];
  const formats = [...new Set(hosted.map((r) => r.format))].sort();
  const toggle = (name: string) =>
    setSelected((cur) => (cur.includes(name) ? cur.filter((n) => n !== name) : [...cur, name]));
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("jobs.reindex.title")}</CardTitle>
      </CardHeader>
      <CardContent>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            reindex.mutate({
              repositories: selected.length ? selected : undefined,
              format: format || undefined,
              restore_metadata: restore,
            });
          }}
        >
          <p className="text-sm text-muted-foreground">{t("jobs.reindex.description")}</p>
          <fieldset className="grid gap-2">
            <legend className="mb-1.5 text-sm font-medium">{t("jobs.reindex.repositories")}</legend>
            <span className="flex flex-wrap gap-4">
              {hosted.map((r) => (
                <Label key={r.name}>
                  <input
                    type="checkbox"
                    checked={selected.includes(r.name)}
                    onChange={() => toggle(r.name)}
                  />
                  {r.name}
                </Label>
              ))}
            </span>
          </fieldset>
          <Field label={t("jobs.reindex.format")} hint={t("jobs.reindex.formatHint")}>
            <Select value={format} onChange={(e) => setFormat(e.target.value)}>
              <option value="">{t("jobs.reindex.noFormat")}</option>
              {formats.map((f) => (
                <option key={f} value={f}>
                  {f}
                </option>
              ))}
            </Select>
          </Field>
          <Label>
            <input type="checkbox" checked={restore} onChange={(e) => setRestore(e.target.checked)} />
            {t("jobs.reindex.restore")}
          </Label>
          <div>
            <Button type="submit" disabled={reindex.isPending || (!selected.length && !format)}>
              <RefreshCw />
              {t("jobs.reindex.start")}
            </Button>
          </div>
          <ErrorMessage error={reindex.error} />
          {reindex.isSuccess ? <Alert variant="success">{t("jobs.reindex.requested")}</Alert> : null}
        </form>
      </CardContent>
    </Card>
  );
}

function OrphansCard() {
  const { t, i18n } = useTranslation();
  const report = useOrphanReport();
  const del = useDeleteOrphans();
  const data = report.data;
  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between">
        <CardTitle>{t("jobs.orphans.title")}</CardTitle>
        {data && data.items.length > 0 ? (
          <Button
            variant="destructive"
            size="sm"
            disabled={del.isPending}
            onClick={() => {
              if (window.confirm(t("jobs.orphans.confirmDelete", { count: data.items.length }))) del.mutate();
            }}
          >
            <Trash2 />
            {t("jobs.orphans.delete")}
          </Button>
        ) : null}
      </CardHeader>
      <CardContent className="grid gap-4">
        <ErrorMessage error={report.error ?? del.error} />
        {del.data ? (
          <Alert variant="success">
            {t("jobs.orphans.deleted", {
              count: del.data.deleted,
              size: formatBytes(del.data.bytes),
              kept: del.data.kept,
            })}
          </Alert>
        ) : null}
        {report.isPending ? (
          <Loading />
        ) : !data ? (
          <Empty>{t("jobs.orphans.none")}</Empty>
        ) : (
          <>
            <p className="text-sm">
              {t("jobs.orphans.summary", {
                date: formatDate(data.generated_at, i18n.language),
                scanned: data.scanned,
                count: data.orphans,
                size: formatBytes(data.orphan_bytes),
              })}
              {data.truncated ? ` ${t("jobs.orphans.truncated", { shown: data.items.length })}` : ""}
            </p>
            <p className="font-mono text-xs text-muted-foreground">{data.key}</p>
            {data.items.length === 0 ? (
              <Empty>{t("jobs.orphans.clean")}</Empty>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("jobs.orphans.object")}</TableHead>
                    <TableHead>{t("cleanup.size")}</TableHead>
                    <TableHead>{t("jobs.orphans.modified")}</TableHead>
                    <TableHead>{t("jobs.orphans.reason")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {data.items.slice(0, ORPHAN_ROWS).map((o) => (
                    <TableRow key={`${o.bucket}/${o.key}`}>
                      <TableCell className="font-mono text-xs">
                        <span className="block text-muted-foreground">{o.bucket}</span>
                        {o.key}
                      </TableCell>
                      <TableCell className="tabular-nums">{formatBytes(o.size)}</TableCell>
                      <TableCell className="text-muted-foreground">
                        {formatDate(o.last_modified, i18n.language)}
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline">{t(`jobs.orphans.reasons.${o.reason}`)}</Badge>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

export function AdminJobsPage() {
  const { t } = useTranslation();
  return (
    <div className="grid gap-6">
      <PageHeader title={t("jobs.title")} description={t("jobs.description")} />
      <JobsTable />
      <ReindexCard />
      <OrphansCard />
    </div>
  );
}
