import { ArrowLeft, Ban, Play } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import {
  isActive,
  ITEM_STATUSES,
  useCancelMigration,
  useMigration,
  useMigrationItems,
  useResumeMigration,
  type MigrationCounters,
  type MigrationItemStatus,
  type MigrationJob,
} from "@/features/migrations";
import { formatBytes, formatDate } from "@/lib/utils";
import { StatusBadge } from "@/pages/admin-migrations";

const COUNTERS = ["listed", "imported", "skipped", "failed", "derived", "out_of_window"] as const;

function counterLabel(key: (typeof COUNTERS)[number], job: MigrationJob): string {
  return key === "imported" && job.mode === "assess"
    ? "migrations.counters.importable"
    : `migrations.counters.${key}`;
}

function Totals({ job }: { job: MigrationJob }) {
  const { t } = useTranslation();
  const tiles: [string, string][] = [
    ...COUNTERS.map((k): [string, string] => [t(counterLabel(k, job)), String(job.totals[k])]),
    [t("migrations.counters.bytes"), formatBytes(job.totals.bytes)],
  ];
  return (
    <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
      {tiles.map(([label, value]) => (
        <div key={label} className="rounded-md border px-3 py-2">
          <dt className="text-xs text-muted-foreground">{label}</dt>
          <dd className="text-lg font-semibold tabular-nums">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function CounterCells({ counters }: { counters: MigrationCounters }) {
  return (
    <>
      {COUNTERS.map((k) => (
        <TableCell key={k} className="text-right tabular-nums">
          {counters[k]}
        </TableCell>
      ))}
      <TableCell className="text-right tabular-nums">{formatBytes(counters.bytes)}</TableCell>
    </>
  );
}

function Settings({ job }: { job: MigrationJob }) {
  const { t, i18n } = useTranslation();
  const unlimited = t("migrations.unlimited");
  const rows: [string, string][] = [
    [t("migrations.nexusUrl"), job.nexus_url],
    [t("migrations.username"), job.username || "-"],
    [t("migrations.mode"), t(`migrations.modes.${job.mode}`)],
    [t("migrations.conflict"), t(`migrations.conflicts.${job.conflict}`)],
    [
      t("migrations.rateLimit"),
      [
        job.rate_limit_bytes_per_second ? `${formatBytes(job.rate_limit_bytes_per_second)}/s` : unlimited,
        job.rate_limit_files_per_second
          ? t("migrations.filesPerSecond", { n: job.rate_limit_files_per_second })
          : unlimited,
      ].join(" · "),
    ],
    [
      t("migrations.window"),
      job.since || job.until
        ? `${formatDate(job.since, i18n.language)} → ${formatDate(job.until, i18n.language)}`
        : t("migrations.windowAll"),
    ],
    [t("migrations.createdBy"), job.created_by],
    [t("migrations.created"), formatDate(job.created_at, i18n.language)],
    [t("migrations.started"), formatDate(job.started_at, i18n.language)],
    [t("migrations.finished"), formatDate(job.finished_at, i18n.language)],
  ];
  return (
    <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2">
      {rows.map(([label, value]) => (
        <div key={label} className="flex gap-2">
          <dt className="w-36 shrink-0 text-muted-foreground">{label}</dt>
          <dd className="min-w-0 break-all">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Report({ job }: { job: MigrationJob }) {
  const { t } = useTranslation();
  const [status, setStatus] = useState<MigrationItemStatus | "">("");
  const items = useMigrationItems(job.id, status, isActive(job.status));
  const rows = items.data?.pages.flatMap((p) => p.items) ?? [];
  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between gap-4">
        <CardTitle>{t("migrations.report")}</CardTitle>
        <Select
          aria-label={t("migrations.filter")}
          className="w-44"
          value={status}
          onChange={(e) => setStatus(e.target.value as MigrationItemStatus | "")}
        >
          <option value="">{t("migrations.all")}</option>
          {ITEM_STATUSES.map((s) => (
            <option key={s} value={s}>
              {t(`migrations.itemStatuses.${s}`)}
            </option>
          ))}
        </Select>
      </CardHeader>
      <CardContent>
        <ErrorMessage error={items.error} />
        {items.isPending ? (
          <Loading />
        ) : rows.length === 0 ? (
          <Empty>{t("migrations.reportEmpty")}</Empty>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("migrations.path")}</TableHead>
                <TableHead>{t("migrations.status")}</TableHead>
                <TableHead>{t("migrations.reason")}</TableHead>
                <TableHead className="text-right">{t("migrations.counters.bytes")}</TableHead>
                <TableHead>{t("migrations.checksum")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((item) => (
                <TableRow key={item.id}>
                  <TableCell>
                    <span className="block font-mono text-xs break-all">{item.path}</span>
                    <span className="block text-xs text-muted-foreground">
                      {item.repository} → {item.target}
                    </span>
                  </TableCell>
                  <TableCell>
                    <Badge
                      variant={
                        item.status === "failed"
                          ? "destructive"
                          : item.status === "imported"
                            ? "secondary"
                            : "outline"
                      }
                    >
                      {t(`migrations.itemStatuses.${item.status}`)}
                    </Badge>
                  </TableCell>
                  <TableCell className="text-xs">{item.reason ?? ""}</TableCell>
                  <TableCell className="text-right tabular-nums">{formatBytes(item.size)}</TableCell>
                  <TableCell className="text-xs">
                    <Badge variant={item.checksum === "mismatch" ? "destructive" : "outline"}>
                      {t(`migrations.checksums.${item.checksum}`)}
                    </Badge>
                    {item.sha256 || item.sha1 ? (
                      <span
                        className="mt-1 block max-w-48 truncate font-mono text-muted-foreground"
                        title={item.sha256 || item.sha1}
                      >
                        {item.sha256 ? `sha256:${item.sha256}` : `sha1:${item.sha1}`}
                      </span>
                    ) : null}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {items.hasNextPage ? (
          <div className="mt-4 text-center">
            <Button
              variant="outline"
              onClick={() => items.fetchNextPage()}
              disabled={items.isFetchingNextPage}
            >
              {t("common.loadMore")}
            </Button>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

export function AdminMigrationPage() {
  const { t } = useTranslation();
  const id = Number(useParams().id);
  const job = useMigration(id);
  const cancel = useCancelMigration();
  const resume = useResumeMigration();
  if (job.isPending) return <Loading />;
  if (!job.data) return <ErrorMessage error={job.error} />;
  const j = job.data;
  const active = isActive(j.status);
  return (
    <div className="grid gap-6">
      <div>
        <Link className={buttonVariants({ variant: "ghost", size: "sm" })} to="/admin/migrations">
          <ArrowLeft />
          {t("migrations.back")}
        </Link>
      </div>
      <PageHeader
        title={
          <span className="flex items-center gap-3">
            {j.name || `#${j.id}`}
            <StatusBadge status={j.status} />
          </span>
        }
        description={active ? t("migrations.autoRefresh") : undefined}
        actions={
          <>
            {active ? (
              <Button
                variant="outline"
                disabled={cancel.isPending}
                onClick={() => {
                  if (window.confirm(t("migrations.confirmCancel"))) cancel.mutate(j.id);
                }}
              >
                <Ban />
                {t("migrations.cancel")}
              </Button>
            ) : null}
            {j.status === "cancelled" || j.status === "failed" ? (
              <Button disabled={resume.isPending} onClick={() => resume.mutate(j.id)}>
                <Play />
                {t("migrations.resume")}
              </Button>
            ) : null}
          </>
        }
      />
      <ErrorMessage error={cancel.error ?? resume.error ?? job.error} />
      {j.error ? <Alert variant="destructive">{t("migrations.failedWith", { error: j.error })}</Alert> : null}
      <Card>
        <CardHeader>
          <CardTitle>{t("migrations.totals")}</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-6">
          <Totals job={j} />
          {j.current_repository && active ? (
            <p className="text-sm text-muted-foreground">
              {t("migrations.current", { name: j.current_repository })}
            </p>
          ) : null}
          <Settings job={j} />
        </CardContent>
      </Card>
      <Card className="py-2">
        <CardContent className="px-2">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("migrations.source")}</TableHead>
                <TableHead>{t("migrations.target")}</TableHead>
                <TableHead>{t("migrations.action")}</TableHead>
                {COUNTERS.map((k) => (
                  <TableHead key={k} className="text-right">
                    {t(counterLabel(k, j))}
                  </TableHead>
                ))}
                <TableHead className="text-right">{t("migrations.counters.bytes")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {j.repositories.map((r) => (
                <TableRow key={r.source}>
                  <TableCell>
                    <span className="font-medium">{r.source}</span>
                    <span className="block text-xs text-muted-foreground">
                      <span className="font-mono">{r.source_format}</span> · {r.source_type}
                    </span>
                  </TableCell>
                  <TableCell>
                    <Link className="hover:underline" to={`/repositories/${encodeURIComponent(r.target)}`}>
                      {r.target}
                    </Link>
                  </TableCell>
                  <TableCell className="text-xs">
                    <span className="flex flex-wrap items-center gap-1">
                      <Badge variant="outline">{t(`migrations.actions.${r.action}`)}</Badge>
                      <Badge variant={r.done ? "secondary" : "outline"}>
                        {t(r.done ? "migrations.done" : "migrations.pending")}
                      </Badge>
                    </span>
                    {r.message ? <span className="mt-1 block">{r.message}</span> : null}
                  </TableCell>
                  <CounterCells counters={r.counters} />
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
      <Report job={j} />
    </div>
  );
}
