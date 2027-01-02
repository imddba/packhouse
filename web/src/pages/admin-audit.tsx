import { ChevronDown, ChevronRight, Download } from "lucide-react";
import { Fragment, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";

import type { Schemas } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { auditExportUrl, useAudit, type AuditFilters } from "@/features/admin";
import { useRepositories } from "@/features/repositories";
import { formatDate } from "@/lib/utils";

type AuditEntry = Schemas["AuditEntry"];

export const AUDIT_ACTIONS = [
  "login",
  "password_change",
  "password_reset",
  "login_methods_update",
  "user_create",
  "user_update",
  "user_disable",
  "user_groups_sync",
  "group_member_add",
  "group_member_remove",
  "token_create",
  "token_revoke",
  "grant_create",
  "grant_delete",
  "repository_create",
  "repository_update",
  "repository_delete",
  "repository_migration_state",
  "upload",
  "delete",
  "restore",
  "purge",
  "namespace_request",
  "namespace_approve",
  "namespace_reject",
  "namespace_delete",
  "webhook_create",
  "webhook_update",
  "webhook_delete",
  "migration_create",
  "migration_cancel",
  "migration_resume",
  "migration_finish",
  "cleanup_policy_create",
  "cleanup_policy_update",
  "cleanup_policy_delete",
  "cleanup_policy_enable",
  "cleanup_policy_disable",
  "cleanup_policy_run",
  "job_run",
  "reindex",
  "restore_metadata",
  "orphans_delete",
  "rate_limited",
] as const;

const FILTER_KEYS = ["actor", "action", "repository", "result", "since", "until"] as const;

export function useAuditLabels() {
  const { t } = useTranslation();
  return {
    action: (code: string) => t(`audit.actions.${code}`, { defaultValue: code }),
    result: (code: string) => t(`audit.results.${code}`, { defaultValue: code }),
  };
}

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

function toLocalInput(iso: string | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function fromLocalInput(value: FormDataEntryValue | null): string | undefined {
  if (typeof value !== "string" || !value) return undefined;
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}

function DetailsRow({ entry }: { entry: AuditEntry }) {
  const { t } = useTranslation();
  const details = entry.details ?? {};
  const known: [string, unknown][] = [
    [t("audit.path"), entry.path],
    [t("audit.version"), details.version],
    [t("audit.reason"), details.reason ?? details.error],
    [t("audit.code"), details.code],
    [t("audit.requestId"), details.request_id],
    [t("audit.remoteAddr"), entry.remote_addr],
  ];
  const rest = Object.fromEntries(
    Object.entries(details).filter(
      ([k]) => !["version", "reason", "error", "code", "request_id"].includes(k),
    ),
  );
  return (
    <TableRow className="bg-muted/40 hover:bg-muted/40">
      <TableCell colSpan={6}>
        <dl className="grid gap-x-4 gap-y-1 text-xs sm:grid-cols-[max-content_1fr]">
          {known
            .filter(([, v]) => v !== undefined && v !== null && v !== "")
            .map(([label, v]) => (
              <Fragment key={label}>
                <dt className="text-muted-foreground">{label}</dt>
                <dd className="font-mono break-all">{String(v)}</dd>
              </Fragment>
            ))}
          {Object.keys(rest).length ? (
            <>
              <dt className="text-muted-foreground">{t("audit.otherDetails")}</dt>
              <dd>
                <pre className="font-mono break-all whitespace-pre-wrap">{JSON.stringify(rest, null, 2)}</pre>
              </dd>
            </>
          ) : null}
        </dl>
      </TableCell>
    </TableRow>
  );
}

export function AdminAuditPage() {
  const { t, i18n } = useTranslation();
  const labels = useAuditLabels();
  const [params, setParams] = useSearchParams();
  const filters: AuditFilters = Object.fromEntries(
    FILTER_KEYS.map((k) => [k, params.get(k) ?? undefined]),
  ) as AuditFilters;
  const audit = useAudit(filters);
  const repos = useRepositories();
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const items = audit.data?.pages.flatMap((p) => p.items) ?? [];

  const apply = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    const next = new URLSearchParams();
    for (const k of ["actor", "action", "repository", "result"] as const) {
      const v = String(data.get(k) ?? "").trim();
      if (v) next.set(k, v);
    }
    for (const k of ["since", "until"] as const) {
      const v = fromLocalInput(data.get(k));
      if (v) next.set(k, v);
    }
    setOpen({});
    setParams(next);
  };

  return (
    <div>
      <PageHeader
        title={t("admin.audit")}
        actions={
          <a className={buttonVariants({ variant: "outline" })} href={auditExportUrl(filters)} download>
            <Download />
            {t("audit.export")}
          </a>
        }
      />
      <Card className="mb-4">
        <CardContent>
          <form
            key={params.toString()}
            className="grid gap-3 sm:grid-cols-3 lg:grid-cols-6"
            onSubmit={apply}
            aria-label={t("audit.filters")}
          >
            <Field label={t("admin.actor")}>
              <Input name="actor" defaultValue={filters.actor ?? ""} />
            </Field>
            <Field label={t("admin.action")}>
              <Select name="action" defaultValue={filters.action ?? ""}>
                <option value="">{t("audit.any")}</option>
                {filters.action && !(AUDIT_ACTIONS as readonly string[]).includes(filters.action) ? (
                  <option value={filters.action}>{labels.action(filters.action)}</option>
                ) : null}
                {AUDIT_ACTIONS.map((a) => (
                  <option key={a} value={a}>
                    {labels.action(a)}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t("repositories.name")}>
              <Select name="repository" defaultValue={filters.repository ?? ""}>
                <option value="">{t("audit.any")}</option>
                {filters.repository && !repos.data?.some((r) => r.name === filters.repository) ? (
                  <option value={filters.repository}>{filters.repository}</option>
                ) : null}
                {repos.data?.map((r) => (
                  <option key={r.name} value={r.name}>
                    {r.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t("admin.result")}>
              <Select name="result" defaultValue={filters.result ?? ""}>
                <option value="">{t("audit.any")}</option>
                <option value="success">{labels.result("success")}</option>
                <option value="failure">{labels.result("failure")}</option>
              </Select>
            </Field>
            <Field label={t("audit.since")}>
              <Input type="datetime-local" name="since" defaultValue={toLocalInput(filters.since)} />
            </Field>
            <Field label={t("audit.until")}>
              <Input type="datetime-local" name="until" defaultValue={toLocalInput(filters.until)} />
            </Field>
            <div className="flex gap-2 sm:col-span-3 lg:col-span-6">
              <Button type="submit">{t("audit.apply")}</Button>
              <Button
                variant="outline"
                onClick={() => {
                  setOpen({});
                  setParams(new URLSearchParams());
                }}
              >
                {t("audit.reset")}
              </Button>
              <span className="self-center text-xs text-muted-foreground">{t("audit.exportHint")}</span>
            </div>
          </form>
        </CardContent>
      </Card>
      <ErrorMessage error={audit.error} />
      <Card className="py-2">
        <CardContent className="px-2">
          {audit.isPending ? (
            <Loading />
          ) : items.length === 0 ? (
            <Empty>{t("admin.noAudit")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-8" />
                  <TableHead>{t("admin.time")}</TableHead>
                  <TableHead>{t("admin.actor")}</TableHead>
                  <TableHead>{t("admin.action")}</TableHead>
                  <TableHead>{t("admin.target")}</TableHead>
                  <TableHead>{t("admin.result")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((e, i) => {
                  const key = `${i}-${e.occurred_at}-${e.actor}-${e.action}`;
                  const expanded = !!open[key];
                  return (
                    <Fragment key={key}>
                      <TableRow>
                        <TableCell>
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-expanded={expanded}
                            aria-label={t(expanded ? "audit.hideDetails" : "audit.showDetails")}
                            onClick={() => setOpen({ ...open, [key]: !expanded })}
                          >
                            {expanded ? <ChevronDown /> : <ChevronRight />}
                          </Button>
                        </TableCell>
                        <TableCell className="whitespace-nowrap text-muted-foreground">
                          {formatDate(e.occurred_at, i18n.language)}
                        </TableCell>
                        <TableCell>
                          {e.actor}
                          {e.remote_addr ? (
                            <span className="ml-1 text-xs text-muted-foreground">{e.remote_addr}</span>
                          ) : null}
                        </TableCell>
                        <TableCell title={e.action}>{labels.action(e.action)}</TableCell>
                        <TableCell className="max-w-md truncate font-mono text-xs" title={e.path}>
                          {[e.repository, e.path].filter(Boolean).join(" / ")}
                        </TableCell>
                        <TableCell>
                          <Badge variant={e.result === "success" ? "outline" : "destructive"}>
                            {labels.result(e.result)}
                          </Badge>
                        </TableCell>
                      </TableRow>
                      {expanded ? <DetailsRow entry={e} /> : null}
                    </Fragment>
                  );
                })}
              </TableBody>
            </Table>
          )}
          {audit.hasNextPage ? (
            <div className="my-3 text-center">
              <Button variant="outline" onClick={() => audit.fetchNextPage()}>
                {t("common.loadMore")}
              </Button>
            </div>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
