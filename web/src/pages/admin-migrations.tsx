import { Plug, Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import {
  useConnectNexus,
  useCreateMigration,
  useMigrations,
  type MigrationJobInput,
  type MigrationJobStatus,
  type NexusRepository,
} from "@/features/migrations";
import { formatDate } from "@/lib/utils";

const MIB = 1024 * 1024;

export function StatusBadge({ status }: { status: MigrationJobStatus }) {
  const { t } = useTranslation();
  const variant =
    status === "failed"
      ? "destructive"
      : status === "succeeded"
        ? "secondary"
        : status === "running"
          ? "default"
          : "outline";
  return <Badge variant={variant}>{t(`migrations.statuses.${status}`)}</Badge>;
}

export function AdminMigrationsPage() {
  const { t, i18n } = useTranslation();
  const jobs = useMigrations();
  const items = jobs.data?.pages.flatMap((p) => p.items) ?? [];
  return (
    <div>
      <PageHeader
        title={t("migrations.title")}
        description={t("migrations.description")}
        actions={
          <Link className={buttonVariants()} to="/admin/migrations/new">
            <Plus />
            {t("migrations.new")}
          </Link>
        }
      />
      <ErrorMessage error={jobs.error} />
      <Card className="py-2">
        <CardContent className="px-2">
          {jobs.isPending ? (
            <Loading />
          ) : items.length === 0 ? (
            <Empty>{t("migrations.empty")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("migrations.name")}</TableHead>
                  <TableHead>{t("migrations.status")}</TableHead>
                  <TableHead>{t("migrations.mode")}</TableHead>
                  <TableHead>{t("migrations.progress")}</TableHead>
                  <TableHead>{t("migrations.created")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((j) => (
                  <TableRow key={j.id}>
                    <TableCell>
                      <Link className="font-medium hover:underline" to={`/admin/migrations/${j.id}`}>
                        {j.name || `#${j.id}`}
                      </Link>
                      <span className="block font-mono text-xs text-muted-foreground">{j.nexus_url}</span>
                    </TableCell>
                    <TableCell>
                      <StatusBadge status={j.status} />
                    </TableCell>
                    <TableCell>{t(`migrations.modes.${j.mode}`)}</TableCell>
                    <TableCell className="text-xs tabular-nums">
                      {t("migrations.progressSummary", {
                        imported: j.totals.imported,
                        listed: j.totals.listed,
                        failed: j.totals.failed,
                      })}
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {formatDate(j.created_at, i18n.language)}
                      <span className="block text-xs">{j.created_by}</span>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          {jobs.hasNextPage ? (
            <div className="mt-4 text-center">
              <Button
                variant="outline"
                onClick={() => jobs.fetchNextPage()}
                disabled={jobs.isFetchingNextPage}
              >
                {t("common.loadMore")}
              </Button>
            </div>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}

type Values = {
  url: string;
  username: string;
  password: string;
  name: string;
  mode: "import" | "assess";
  conflict: "skip" | "overwrite";
  rateMiB: string;
  rateFiles: string;
  since: string;
  until: string;
};

type Selection = Record<string, { checked: boolean; target: string }>;

function toIso(local: string): string | undefined {
  return local ? new Date(local).toISOString() : undefined;
}

function positive(value: string, factor = 1): number | undefined {
  const n = Number(value);
  return value && n > 0 ? Math.round(n * factor) : undefined;
}

function toJobInput(v: Values, repos: NexusRepository[], selection: Selection): MigrationJobInput {
  return {
    name: v.name.trim() || undefined,
    connection: {
      url: v.url.trim(),
      username: v.username.trim() || undefined,
      password: v.password || undefined,
    },
    mode: v.mode,
    conflict: v.conflict,
    rate_limit_bytes_per_second: positive(v.rateMiB, MIB),
    rate_limit_files_per_second: positive(v.rateFiles),
    since: toIso(v.since),
    until: toIso(v.until),
    repositories: repos
      .filter((r) => selection[r.name]?.checked)
      .map((r) => ({
        source: r.name,
        target: selection[r.name]?.target.trim() || r.name,
        create: true,
      })),
  };
}

function plan(r: NexusRepository): string {
  if (!r.supported) return "migrations.unsupported";
  if (r.type === "proxy") return "migrations.planConfigure";
  if (r.type === "group") return "migrations.planGroup";
  return "migrations.planImport";
}

function NexusRepositories({
  repos,
  selection,
  onChange,
}: {
  repos: NexusRepository[];
  selection: Selection;
  onChange: (s: Selection) => void;
}) {
  const { t } = useTranslation();
  const supported = repos.filter((r) => r.supported);
  const allChecked = supported.length > 0 && supported.every((r) => selection[r.name]?.checked);
  const set = (name: string, patch: Partial<Selection[string]>) =>
    onChange({
      ...selection,
      [name]: { checked: false, target: name, ...selection[name], ...patch },
    });
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>
            <input
              type="checkbox"
              aria-label={t("migrations.selectAll")}
              checked={allChecked}
              disabled={supported.length === 0}
              onChange={(e) =>
                onChange(
                  Object.fromEntries(
                    supported.map((r) => [
                      r.name,
                      { target: selection[r.name]?.target ?? r.name, checked: e.target.checked },
                    ]),
                  ),
                )
              }
            />
          </TableHead>
          <TableHead>{t("migrations.source")}</TableHead>
          <TableHead>{t("repositories.format")}</TableHead>
          <TableHead>{t("migrations.plan")}</TableHead>
          <TableHead>{t("migrations.target")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {repos.map((r) => {
          const row = selection[r.name];
          return (
            <TableRow key={r.name} className={r.supported ? undefined : "text-muted-foreground"}>
              <TableCell>
                <input
                  type="checkbox"
                  aria-label={t("migrations.select", { name: r.name })}
                  disabled={!r.supported}
                  checked={!!row?.checked}
                  onChange={(e) => set(r.name, { checked: e.target.checked })}
                />
              </TableCell>
              <TableCell>
                <span className="font-medium">{r.name}</span>
                {r.remote_url ? (
                  <span className="block font-mono text-xs text-muted-foreground">
                    {t("migrations.remote", { url: r.remote_url })}
                  </span>
                ) : null}
                {r.members?.length ? (
                  <span className="block text-xs text-muted-foreground">
                    {t("migrations.members", { members: r.members.join(", ") })}
                  </span>
                ) : null}
              </TableCell>
              <TableCell className="text-xs">
                <span className="font-mono">{r.format}</span> · {r.type}
              </TableCell>
              <TableCell className="text-xs">
                {r.supported ? t(plan(r)) : <Badge variant="outline">{t(plan(r))}</Badge>}
              </TableCell>
              <TableCell>
                {r.supported ? (
                  <>
                    <Input
                      aria-label={t("migrations.targetFor", { name: r.name })}
                      className="h-8"
                      value={row?.target ?? r.name}
                      onChange={(e) => set(r.name, { target: e.target.value })}
                    />
                    {r.packhouse_exists ? (
                      <span className="mt-1 block text-xs text-muted-foreground">
                        {t("migrations.exists", { type: r.packhouse_type ?? "" })}
                      </span>
                    ) : null}
                  </>
                ) : null}
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

export function NewMigrationPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const connect = useConnectNexus();
  const create = useCreateMigration();
  const [selection, setSelection] = useState<Selection>({});
  const [noSelection, setNoSelection] = useState(false);
  const form = useForm<Values>({
    defaultValues: {
      url: "",
      username: "",
      password: "",
      name: "",
      mode: "import",
      conflict: "skip",
      rateMiB: "",
      rateFiles: "",
      since: "",
      until: "",
    },
  });
  const errors = form.formState.errors;
  const repos = connect.data;

  const onConnect = form.handleSubmit((v) =>
    connect.mutate(
      { url: v.url.trim(), username: v.username.trim() || undefined, password: v.password || undefined },
      { onSuccess: () => setSelection({}) },
    ),
  );

  const onCreate = form.handleSubmit((v) => {
    const input = toJobInput(v, repos ?? [], selection);
    setNoSelection(input.repositories.length === 0);
    if (input.repositories.length === 0) return;
    create.mutate(input, { onSuccess: (job) => navigate(`/admin/migrations/${job.id}`) });
  });

  return (
    <div className="mx-auto grid max-w-5xl gap-6">
      <PageHeader title={t("migrations.new")} description={t("migrations.newDescription")} />
      <Card>
        <CardHeader>
          <CardTitle>{t("migrations.connection")}</CardTitle>
        </CardHeader>
        <CardContent>
          <form className="grid gap-4 md:grid-cols-3" onSubmit={onConnect} noValidate>
            <Field label={t("migrations.nexusUrl")} error={errors.url ? t("validation.required") : undefined}>
              <Input placeholder="https://nexus.example.com" {...form.register("url", { required: true })} />
            </Field>
            <Field label={t("migrations.username")}>
              <Input autoComplete="off" {...form.register("username")} />
            </Field>
            <Field label={t("migrations.password")}>
              <Input type="password" autoComplete="new-password" {...form.register("password")} />
            </Field>
            <span className="text-xs text-muted-foreground md:col-span-3">
              {t("migrations.connectionHint")}
            </span>
            <div className="md:col-span-3">
              <Button type="submit" variant="outline" disabled={connect.isPending}>
                <Plug />
                {t("migrations.testConnection")}
              </Button>
            </div>
          </form>
          <div className="mt-4 grid gap-2">
            <ErrorMessage error={connect.error} />
            {repos ? <Alert variant="success">{t("migrations.connected", { n: repos.length })}</Alert> : null}
          </div>
        </CardContent>
      </Card>
      {repos ? (
        <form className="grid gap-6" onSubmit={onCreate} noValidate>
          <Card>
            <CardHeader>
              <CardTitle>{t("migrations.repositories")}</CardTitle>
            </CardHeader>
            <CardContent className="grid gap-2">
              {repos.length === 0 ? (
                <Empty>{t("migrations.noRepositories")}</Empty>
              ) : (
                <NexusRepositories repos={repos} selection={selection} onChange={setSelection} />
              )}
              <span className="text-xs text-muted-foreground">{t("migrations.repositoriesHint")}</span>
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t("migrations.options")}</CardTitle>
            </CardHeader>
            <CardContent className="grid gap-4 md:grid-cols-2">
              <Field label={t("migrations.jobName")} hint={t("migrations.jobNameHint")}>
                <Input {...form.register("name")} />
              </Field>
              <Field label={t("migrations.mode")} hint={t("migrations.modeHint")}>
                <Select {...form.register("mode")}>
                  <option value="import">{t("migrations.modes.import")}</option>
                  <option value="assess">{t("migrations.modes.assess")}</option>
                </Select>
              </Field>
              <Field label={t("migrations.conflict")} hint={t("migrations.conflictHint")}>
                <Select {...form.register("conflict")}>
                  <option value="skip">{t("migrations.conflicts.skip")}</option>
                  <option value="overwrite">{t("migrations.conflicts.overwrite")}</option>
                </Select>
              </Field>
              <div />
              <Field label={t("migrations.rateBytes")} hint={t("migrations.rateHint")}>
                <Input type="number" min={0} step="any" {...form.register("rateMiB")} />
              </Field>
              <Field label={t("migrations.rateFiles")} hint={t("migrations.rateHint")}>
                <Input type="number" min={0} {...form.register("rateFiles")} />
              </Field>
              <Field label={t("migrations.since")} hint={t("migrations.windowHint")}>
                <Input type="datetime-local" {...form.register("since")} />
              </Field>
              <Field label={t("migrations.until")} hint={t("migrations.windowHint")}>
                <Input type="datetime-local" {...form.register("until")} />
              </Field>
            </CardContent>
          </Card>
          <div className="grid gap-2">
            <ErrorMessage error={create.error} />
            {noSelection ? <Alert variant="destructive">{t("migrations.selectRequired")}</Alert> : null}
          </div>
          <div className="flex gap-2">
            <Button type="submit" disabled={create.isPending}>
              {t("migrations.create")}
            </Button>
            <Button variant="outline" onClick={() => navigate("/admin/migrations")}>
              {t("common.cancel")}
            </Button>
          </div>
        </form>
      ) : null}
    </div>
  );
}
