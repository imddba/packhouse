import { ArrowLeft, Eye, LoaderCircle, Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Select, Textarea } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import {
  useCleanupPolicies,
  useCleanupPreview,
  useDeleteCleanupPolicy,
  useSaveCleanupPolicy,
  useSetCleanupPolicyEnabled,
  useStartCleanupPreview,
  type CleanupPolicy,
  type CleanupPreviewRun,
  type CleanupRules,
} from "@/features/cleanup";
import { useRepository } from "@/features/repositories";
import { formatBytes, formatDate } from "@/lib/utils";

const MIB = 1024 * 1024;

type Values = {
  name: string;
  olderThanDays: string;
  notDownloadedDays: string;
  keepLatest: string;
  releaseType: string;
  minKeep: string;
  excludeVersions: string;
  maxCacheMiB: string;
};

const empty: Values = {
  name: "",
  olderThanDays: "",
  notDownloadedDays: "",
  keepLatest: "",
  releaseType: "",
  minKeep: "",
  excludeVersions: "",
  maxCacheMiB: "",
};

function positive(v: string): number | undefined {
  const n = Number(v);
  return v.trim() !== "" && Number.isFinite(n) && n > 0 ? Math.floor(n) : undefined;
}

function toRules(v: Values, proxy: boolean): CleanupRules {
  const common = {
    older_than_days: positive(v.olderThanDays),
    not_downloaded_days: positive(v.notDownloadedDays),
  };
  if (proxy) {
    const mib = positive(v.maxCacheMiB);
    return { ...common, max_cache_bytes: mib === undefined ? undefined : mib * MIB };
  }
  const exclude = v.excludeVersions
    .split("\n")
    .map((s) => s.trim())
    .filter(Boolean);
  return {
    ...common,
    keep_latest: positive(v.keepLatest),
    release_type: v.releaseType || undefined,
    min_keep: positive(v.minKeep),
    exclude_versions: exclude.length ? exclude : undefined,
  };
}

function str(n?: number): string {
  return n ? String(n) : "";
}

function toValues(p: CleanupPolicy): Values {
  const r = p.rules;
  return {
    name: p.name,
    olderThanDays: str(r.older_than_days),
    notDownloadedDays: str(r.not_downloaded_days),
    keepLatest: str(r.keep_latest),
    releaseType: r.release_type ?? "",
    minKeep: str(r.min_keep),
    excludeVersions: (r.exclude_versions ?? []).join("\n"),
    maxCacheMiB: r.max_cache_bytes ? String(Math.round(r.max_cache_bytes / MIB)) : "",
  };
}

function RuleBadges({ rules }: { rules: CleanupRules }) {
  const { t } = useTranslation();
  const items: string[] = [];
  if (rules.older_than_days) items.push(t("cleanup.summary.olderThan", { count: rules.older_than_days }));
  if (rules.not_downloaded_days)
    items.push(t("cleanup.summary.notDownloaded", { count: rules.not_downloaded_days }));
  if (rules.keep_latest) items.push(t("cleanup.summary.keepLatest", { count: rules.keep_latest }));
  if (rules.release_type) items.push(t(`cleanup.releaseTypes.${rules.release_type}`));
  if (rules.max_cache_bytes)
    items.push(t("cleanup.summary.quota", { size: formatBytes(rules.max_cache_bytes) }));
  if (rules.min_keep) items.push(t("cleanup.summary.minKeep", { count: rules.min_keep }));
  for (const v of rules.exclude_versions ?? []) items.push(t("cleanup.summary.exclude", { pattern: v }));
  return (
    <span className="flex flex-wrap gap-1">
      {items.map((s) => (
        <Badge key={s} variant="outline">
          {s}
        </Badge>
      ))}
    </span>
  );
}

function PreviewProgress({ run }: { run: CleanupPreviewRun }) {
  const { t, i18n } = useTranslation();
  if (run.status === "failed") {
    return <Alert variant="destructive">{t("cleanup.previewFailed", { error: run.error ?? "" })}</Alert>;
  }
  return (
    <output className="flex items-center gap-2 text-sm text-muted-foreground">
      <LoaderCircle className="size-4 animate-spin" />
      {run.status === "queued"
        ? t("cleanup.previewQueued", { date: formatDate(run.requested_at, i18n.language) })
        : t("cleanup.previewRunning", { count: run.found, size: formatBytes(run.found_bytes) })}
    </output>
  );
}

function PreviewCard({
  policy,
  repo,
  proxy,
  onClose,
}: {
  policy: CleanupPolicy;
  repo: string;
  proxy: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const run = useCleanupPreview(repo, policy.id);
  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between">
        <CardTitle>{t("cleanup.previewOf", { name: policy.name })}</CardTitle>
        <Button variant="outline" size="sm" onClick={onClose}>
          {t("webhooks.close")}
        </Button>
      </CardHeader>
      <CardContent className="grid gap-4">
        <ErrorMessage error={run.error} />
        {run.isPending ? <Loading /> : null}
        {run.data && !run.data.result ? <PreviewProgress run={run.data} /> : null}
        {run.data?.result ? (
          <PreviewResult
            preview={run.data.result}
            proxy={proxy}
            stale={!run.data.current}
            enabled={policy.enabled}
          />
        ) : null}
      </CardContent>
    </Card>
  );
}

function PreviewResult({
  preview,
  proxy,
  stale,
  enabled,
}: {
  preview: NonNullable<CleanupPreviewRun["result"]>;
  proxy: boolean;
  stale: boolean;
  enabled: boolean;
}) {
  const { t, i18n } = useTranslation();
  return (
    <>
      {stale ? <Alert>{t("cleanup.previewStale")}</Alert> : null}
      <p className="text-sm">
        {t("cleanup.previewTotal", { count: preview.total, size: formatBytes(preview.total_bytes) })}
        {preview.truncated ? ` ${t("cleanup.previewTruncated", { shown: preview.items.length })}` : ""}
      </p>
      {preview.items.length === 0 ? (
        <Empty>{t("cleanup.previewEmpty")}</Empty>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{proxy ? t("cleanup.path") : t("cleanup.packageVersion")}</TableHead>
              <TableHead>{t("cleanup.files")}</TableHead>
              <TableHead>{t("cleanup.size")}</TableHead>
              <TableHead>{t("cleanup.since")}</TableHead>
              <TableHead>{t("cleanup.lastDownloaded")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {preview.items.map((c) => (
              <TableRow key={c.path ?? `${c.package}@${c.version}`}>
                <TableCell className="font-mono text-xs">
                  {c.path ?? `${c.package ?? ""} ${c.version ?? ""}`}
                </TableCell>
                <TableCell className="tabular-nums">{c.files}</TableCell>
                <TableCell className="tabular-nums">{formatBytes(c.size)}</TableCell>
                <TableCell className="text-muted-foreground">{formatDate(c.since, i18n.language)}</TableCell>
                <TableCell className="text-muted-foreground">
                  {c.last_downloaded_at
                    ? formatDate(c.last_downloaded_at, i18n.language)
                    : t("cleanup.never")}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {enabled || stale ? null : <p className="text-sm text-muted-foreground">{t("cleanup.previewNext")}</p>}
    </>
  );
}

function PolicyForm({
  repo,
  proxy,
  editing,
  onDone,
}: {
  repo: string;
  proxy: boolean;
  editing: CleanupPolicy | null;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const save = useSaveCleanupPolicy(repo);
  const form = useForm<Values>({ values: editing ? toValues(editing) : empty });
  const onSubmit = form.handleSubmit((v) =>
    save.mutate(
      { id: editing?.id, body: { name: v.name.trim(), rules: toRules(v, proxy) } },
      {
        onSuccess: () => {
          form.reset(empty);
          onDone();
        },
      },
    ),
  );
  return (
    <Card>
      <CardHeader>
        <CardTitle>{editing ? t("cleanup.edit", { name: editing.name }) : t("cleanup.new")}</CardTitle>
      </CardHeader>
      <CardContent>
        <form className="grid gap-4 md:grid-cols-2" onSubmit={onSubmit} noValidate>
          <Field label={t("cleanup.name")}>
            <Input {...form.register("name", { required: true })} />
          </Field>
          <Field label={t("cleanup.olderThanDays")} hint={t("cleanup.olderThanDaysHint")}>
            <Input type="number" min={0} {...form.register("olderThanDays")} />
          </Field>
          <Field label={t("cleanup.notDownloadedDays")} hint={t("cleanup.notDownloadedDaysHint")}>
            <Input type="number" min={0} {...form.register("notDownloadedDays")} />
          </Field>
          {proxy ? (
            <Field label={t("cleanup.maxCache")} hint={t("cleanup.maxCacheHint")}>
              <Input type="number" min={0} {...form.register("maxCacheMiB")} />
            </Field>
          ) : (
            <>
              <Field label={t("cleanup.keepLatest")} hint={t("cleanup.keepLatestHint")}>
                <Input type="number" min={0} {...form.register("keepLatest")} />
              </Field>
              <Field label={t("cleanup.releaseType")}>
                <Select {...form.register("releaseType")}>
                  <option value="">{t("cleanup.releaseTypes.any")}</option>
                  <option value="snapshot">{t("cleanup.releaseTypes.snapshot")}</option>
                  <option value="prerelease">{t("cleanup.releaseTypes.prerelease")}</option>
                </Select>
              </Field>
              <Field label={t("cleanup.minKeep")} hint={t("cleanup.minKeepHint")}>
                <Input type="number" min={0} {...form.register("minKeep")} />
              </Field>
              <Field label={t("cleanup.excludeVersions")} hint={t("cleanup.excludeVersionsHint")}>
                <Textarea rows={3} {...form.register("excludeVersions")} />
              </Field>
            </>
          )}
          <div className="flex gap-2 md:col-span-2">
            <Button type="submit" disabled={save.isPending}>
              <Plus />
              {editing ? t("cleanup.save") : t("cleanup.create")}
            </Button>
            {editing ? (
              <Button type="button" variant="outline" onClick={onDone}>
                {t("common.cancel")}
              </Button>
            ) : null}
          </div>
          <div className="md:col-span-2">
            <ErrorMessage error={save.error} />
            <p className="text-xs text-muted-foreground">{t("cleanup.createHint")}</p>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

export function AdminCleanupPage() {
  const { t, i18n } = useTranslation();
  const name = useParams().name ?? "";
  const repo = useRepository(name);
  const policies = useCleanupPolicies(name);
  const del = useDeleteCleanupPolicy(name);
  const preview = useStartCleanupPreview();
  const toggle = useSetCleanupPolicyEnabled(name);
  const [editing, setEditing] = useState<CleanupPolicy | null>(null);
  const [shown, setShown] = useState<CleanupPolicy | null>(null);
  const proxy = repo.data?.type === "proxy";
  const items = policies.data?.items ?? [];
  const defaults = policies.data?.default_rules;

  return (
    <div className="grid gap-6">
      <PageHeader
        title={t("cleanup.title", { name })}
        description={t("cleanup.description")}
        actions={
          <Link className={buttonVariants({ variant: "outline" })} to="/admin/repositories">
            <ArrowLeft />
            {t("admin.repositories")}
          </Link>
        }
      />
      <ErrorMessage error={repo.error ?? policies.error} />
      {repo.data && repo.data.type === "group" ? (
        <Alert>{t("cleanup.groupUnsupported")}</Alert>
      ) : repo.isPending ? (
        <Loading />
      ) : (
        <>
          {defaults ? (
            <Alert>
              <p>{t("cleanup.defaultActive")}</p>
              <span className="mt-2 block">
                <RuleBadges rules={defaults} />
              </span>
            </Alert>
          ) : null}
          <PolicyForm repo={name} proxy={proxy} editing={editing} onDone={() => setEditing(null)} />
          <Card className="py-2">
            <CardContent className="px-2">
              <ErrorMessage error={del.error ?? preview.error ?? toggle.error} />
              {policies.isPending ? (
                <Loading />
              ) : items.length === 0 ? (
                <Empty>{t("cleanup.empty")}</Empty>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("cleanup.name")}</TableHead>
                      <TableHead>{t("cleanup.rules")}</TableHead>
                      <TableHead>{t("admin.status")}</TableHead>
                      <TableHead>{t("cleanup.lastRun")}</TableHead>
                      <TableHead />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {items.map((p) => (
                      <TableRow key={p.id}>
                        <TableCell className="font-medium">{p.name}</TableCell>
                        <TableCell>
                          <RuleBadges rules={p.rules} />
                        </TableCell>
                        <TableCell>
                          <Badge variant={p.enabled ? "secondary" : "outline"}>
                            {t(p.enabled ? "webhooks.enabled" : "webhooks.disabled")}
                          </Badge>
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">
                          {p.last_run_at
                            ? t("cleanup.lastRunResult", {
                                date: formatDate(p.last_run_at, i18n.language),
                                count: p.last_run_deleted,
                                size: formatBytes(p.last_run_bytes),
                              })
                            : t("cleanup.neverRun")}
                        </TableCell>
                        <TableCell className="text-right whitespace-nowrap">
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={preview.isPending}
                            onClick={() => preview.mutate(p.id, { onSuccess: () => setShown(p) })}
                          >
                            <Eye />
                            {t("cleanup.preview")}
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={!p.enabled && !p.previewed_at}
                            title={!p.enabled && !p.previewed_at ? t("cleanup.previewFirst") : undefined}
                            onClick={() => toggle.mutate({ id: p.id, enabled: !p.enabled })}
                          >
                            {t(p.enabled ? "admin.disable" : "admin.enable")}
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={t("cleanup.editPolicy", { name: p.name })}
                            onClick={() => setEditing(p)}
                          >
                            <Pencil />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={t("common.delete")}
                            onClick={() => {
                              if (window.confirm(t("cleanup.confirmDelete", { name: p.name }))) {
                                del.mutate(p.id, {
                                  onSuccess: () => setShown((cur) => (cur?.id === p.id ? null : cur)),
                                });
                              }
                            }}
                          >
                            <Trash2 />
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
          {shown ? (
            <PreviewCard
              policy={items.find((p) => p.id === shown.id) ?? shown}
              repo={name}
              proxy={proxy}
              onClose={() => setShown(null)}
            />
          ) : null}
        </>
      )}
    </div>
  );
}
