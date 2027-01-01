import { ArrowDown, ArrowUp, X } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { useNavigate, useParams } from "react-router";

import type { Repository, RepositoryInput } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { Field, Loading, PageHeader } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Select, Textarea } from "@/components/ui/input";
import { splitList } from "@/features/admin";
import { useRepositories, useRepository, useSaveRepository } from "@/features/repositories";
import { useSystemInfo } from "@/features/session";
import { RepositoryMigrationCard } from "@/pages/admin-repository-migration";

type Values = {
  name: string;
  format: string;
  type: "hosted" | "proxy" | "group";
  visibility: "public" | "hidden" | "private";
  writePolicy: "deny_redeploy" | "allow_redeploy" | "read_only";
  versionPolicy: "release" | "snapshot" | "mixed";
  allowedNames: string;
  maxFileSizeMiB: string;
  upstreamNameCheck: boolean;
  upstreamUrl: string;
  mode: "online" | "cache_only";
  metadataTtl: string;
  negativeTtl: string;
  staleGrace: string;
  authType: "" | "basic" | "bearer" | "header";
  authUsername: string;
  authSecret: string;
  authHeader: string;
  sumdbName: string;
  sumdbUrl: string;
  writeMember: string;
};

const MIB = 1024 * 1024;

const UPSTREAM_PLACEHOLDER: Record<string, string> = {
  maven: "https://repo1.maven.org/maven2/",
  go: "https://proxy.golang.org",
};

export function toValues(r?: Repository): Values {
  return {
    name: r?.name ?? "",
    format: r?.format ?? "maven",
    type: r?.type ?? "hosted",
    visibility: r?.visibility ?? "public",
    writePolicy: r?.write_policy ?? "deny_redeploy",
    versionPolicy: r?.settings?.maven?.version_policy ?? "release",
    allowedNames: (r?.allowed_names ?? []).join("\n"),
    maxFileSizeMiB: r?.max_file_size ? String(Math.round(r.max_file_size / MIB)) : "",
    upstreamNameCheck: r?.upstream_name_check ?? true,
    upstreamUrl: r?.proxy?.upstream_url ?? "",
    mode: r?.proxy?.mode ?? "online",
    metadataTtl: String(r?.proxy?.metadata_ttl_seconds ?? 300),
    negativeTtl: String(r?.proxy?.negative_ttl_seconds ?? 60),
    staleGrace: String(r?.proxy?.stale_grace_seconds ?? 86400),
    authType: r?.proxy?.auth_type ?? "",
    authUsername: r?.proxy?.auth_username ?? "",
    authSecret: "",
    authHeader: r?.proxy?.auth_header ?? "",
    sumdbName: r?.settings?.go?.sumdb_name ?? "",
    sumdbUrl: r?.settings?.go?.sumdb_url ?? "",
    writeMember: r?.write_member ?? "",
  };
}

export function toInput(v: Values, members: string[]): RepositoryInput {
  const base: RepositoryInput = {
    name: v.name.trim(),
    format: v.format,
    type: v.type,
    visibility: v.visibility,
  };
  if (v.type === "hosted") {
    return {
      ...base,
      write_policy: v.writePolicy,
      settings: v.format === "maven" ? { maven: { version_policy: v.versionPolicy } } : undefined,
      allowed_names: splitList(v.allowedNames),
      max_file_size: v.maxFileSizeMiB ? Number(v.maxFileSizeMiB) * MIB : undefined,
      upstream_name_check: v.upstreamNameCheck,
    };
  }
  if (v.type === "proxy") {
    return {
      ...base,
      proxy: {
        upstream_url: v.upstreamUrl.trim(),
        mode: v.mode,
        metadata_ttl_seconds: Number(v.metadataTtl),
        negative_ttl_seconds: Number(v.negativeTtl),
        stale_grace_seconds: Number(v.staleGrace),
        auth_type: v.authType,
        auth_username: v.authUsername || undefined,
        auth_secret: v.authSecret || undefined,
        auth_header: v.authHeader || undefined,
      },
      settings:
        v.format === "go"
          ? { go: { sumdb_name: v.sumdbName.trim(), sumdb_url: v.sumdbUrl.trim() } }
          : undefined,
    };
  }
  return { ...base, members, write_member: v.writeMember || undefined };
}

function MembersEditor({
  value,
  onChange,
  candidates,
}: {
  value: string[];
  onChange: (v: string[]) => void;
  candidates: Repository[];
}) {
  const { t } = useTranslation();
  const available = candidates.filter((c) => !value.includes(c.name));
  const move = (i: number, d: number) => {
    const next = [...value];
    const [item] = next.splice(i, 1);
    next.splice(i + d, 0, item as string);
    onChange(next);
  };
  return (
    <div className="grid gap-2">
      <span className="text-sm font-medium">{t("admin.members")}</span>
      <ol className="grid gap-1">
        {value.map((m, i) => (
          <li key={m} className="flex items-center gap-2 rounded-md border px-3 py-1.5 text-sm">
            <span className="w-5 text-muted-foreground">{i + 1}</span>
            <span className="flex-1">{m}</span>
            <Button
              variant="ghost"
              size="icon"
              aria-label={t("admin.moveUp", { name: m })}
              disabled={i === 0}
              onClick={() => move(i, -1)}
            >
              <ArrowUp />
            </Button>
            <Button
              variant="ghost"
              size="icon"
              aria-label={t("admin.moveDown", { name: m })}
              disabled={i === value.length - 1}
              onClick={() => move(i, 1)}
            >
              <ArrowDown />
            </Button>
            <Button
              variant="ghost"
              size="icon"
              aria-label={t("admin.removeMember", { name: m })}
              onClick={() => onChange(value.filter((x) => x !== m))}
            >
              <X />
            </Button>
          </li>
        ))}
      </ol>
      {available.length ? (
        <Select
          aria-label={t("admin.addMember")}
          value=""
          onChange={(e) => e.target.value && onChange([...value, e.target.value])}
        >
          <option value="">{t("admin.addMember")}</option>
          {available.map((c) => (
            <option key={c.name} value={c.name}>
              {c.name} ({t(`repositoryType.${c.type}`)})
            </option>
          ))}
        </Select>
      ) : null}
      <span className="text-xs text-muted-foreground">{t("admin.membersHint")}</span>
    </div>
  );
}

function RepositoryForm({ existing }: { existing?: Repository }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { data: info } = useSystemInfo();
  const repos = useRepositories();
  const save = useSaveRepository(existing?.name);
  const [members, setMembers] = useState<string[]>(existing?.members ?? []);
  const form = useForm<Values>({ defaultValues: toValues(existing) });
  const [type, format, authType] = useWatch({ control: form.control, name: ["type", "format", "authType"] });
  const editing = !!existing;
  const candidates = (repos.data ?? []).filter((r) => r.format === format && r.name !== existing?.name);
  const hostedMembers = members.filter((m) => candidates.find((c) => c.name === m)?.type === "hosted");

  const onSubmit = form.handleSubmit((v) =>
    save.mutate(toInput(v, members), { onSuccess: () => navigate("/admin/repositories") }),
  );

  return (
    <form className="grid gap-6" onSubmit={onSubmit} noValidate>
      <Card>
        <CardHeader>
          <CardTitle>{t("admin.general")}</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          <Field label={t("repositories.name")} hint={t("admin.nameHint")}>
            <Input disabled={editing} {...form.register("name", { required: true })} />
          </Field>
          <Field label={t("repositories.format")}>
            <Select disabled={editing} {...form.register("format")}>
              {(info?.formats ?? ["maven"]).map((f) => (
                <option key={f} value={f}>
                  {f}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t("repositories.type")}>
            <Select disabled={editing} {...form.register("type")}>
              {(["hosted", "proxy", "group"] as const).map((v) => (
                <option key={v} value={v}>
                  {t(`repositoryType.${v}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t("admin.visibility")} hint={t("admin.visibilityHint")}>
            <Select {...form.register("visibility")}>
              {(["public", "hidden", "private"] as const).map((v) => (
                <option key={v} value={v}>
                  {t(`visibility.${v}`)}
                </option>
              ))}
            </Select>
          </Field>
        </CardContent>
      </Card>
      {type === "hosted" ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("repositoryType.hosted")}</CardTitle>
          </CardHeader>
          <CardContent className="grid gap-4 sm:grid-cols-2">
            <Field label={t("admin.writePolicy")}>
              <Select {...form.register("writePolicy")}>
                {(["deny_redeploy", "allow_redeploy", "read_only"] as const).map((v) => (
                  <option key={v} value={v}>
                    {t(`writePolicy.${v}`)}
                  </option>
                ))}
              </Select>
            </Field>
            {format === "maven" ? (
              <Field label={t("admin.versionPolicy")}>
                <Select {...form.register("versionPolicy")}>
                  {(["release", "snapshot", "mixed"] as const).map((v) => (
                    <option key={v} value={v}>
                      {t(`versionPolicy.${v}`)}
                    </option>
                  ))}
                </Select>
              </Field>
            ) : null}
            <Field
              label={t("admin.allowedNames")}
              hint={t(format === "go" ? "admin.allowedNamesHintGo" : "admin.allowedNamesHint")}
            >
              <Textarea rows={3} {...form.register("allowedNames")} />
            </Field>
            <Field label={t("admin.maxFileSize")}>
              <Input type="number" min={1} {...form.register("maxFileSizeMiB")} />
            </Field>
            <div className="grid gap-1.5 sm:col-span-2">
              <Label>
                <input type="checkbox" {...form.register("upstreamNameCheck")} />
                {t("admin.upstreamNameCheck")}
              </Label>
              <span className="text-xs text-muted-foreground">{t("admin.upstreamNameCheckHint")}</span>
            </div>
          </CardContent>
        </Card>
      ) : null}
      {type === "proxy" ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("repositoryType.proxy")}</CardTitle>
          </CardHeader>
          <CardContent className="grid gap-4 sm:grid-cols-2">
            <Field label={t("admin.upstreamUrl")}>
              <Input
                placeholder={UPSTREAM_PLACEHOLDER[format] ?? UPSTREAM_PLACEHOLDER.maven}
                {...form.register("upstreamUrl", { required: true })}
              />
            </Field>
            <Field label={t("admin.mode")}>
              <Select {...form.register("mode")}>
                <option value="online">{t("admin.modeOnline")}</option>
                <option value="cache_only">{t("admin.modeCacheOnly")}</option>
              </Select>
            </Field>
            <Field label={t("admin.metadataTtl")}>
              <Input type="number" min={0} {...form.register("metadataTtl")} />
            </Field>
            <Field label={t("admin.negativeTtl")}>
              <Input type="number" min={0} {...form.register("negativeTtl")} />
            </Field>
            <Field label={t("admin.staleGrace")}>
              <Input type="number" min={0} {...form.register("staleGrace")} />
            </Field>
            <Field label={t("admin.authType")}>
              <Select {...form.register("authType")}>
                <option value="">{t("admin.authNone")}</option>
                <option value="basic">Basic</option>
                <option value="bearer">Bearer</option>
                <option value="header">{t("admin.authHeaderType")}</option>
              </Select>
            </Field>
            {authType === "basic" ? (
              <Field label={t("login.username")}>
                <Input {...form.register("authUsername")} />
              </Field>
            ) : null}
            {authType === "header" ? (
              <Field label={t("admin.authHeader")}>
                <Input placeholder="X-Api-Key" {...form.register("authHeader")} />
              </Field>
            ) : null}
            {authType ? (
              <Field label={t("admin.authSecret")} hint={editing ? t("admin.secretUnchanged") : undefined}>
                <Input type="password" autoComplete="off" {...form.register("authSecret")} />
              </Field>
            ) : null}
            {format === "go" ? (
              <>
                <Field label={t("admin.sumdbName")} hint={t("admin.sumdbNameHint")}>
                  <Input placeholder="sum.golang.org" {...form.register("sumdbName")} />
                </Field>
                <Field label={t("admin.sumdbUrl")} hint={t("admin.sumdbUrlHint")}>
                  <Input placeholder="https://sum.golang.org" {...form.register("sumdbUrl")} />
                </Field>
              </>
            ) : null}
          </CardContent>
        </Card>
      ) : null}
      {type === "group" ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("repositoryType.group")}</CardTitle>
          </CardHeader>
          <CardContent className="grid gap-4">
            <MembersEditor value={members} onChange={setMembers} candidates={candidates} />
            <Field label={t("admin.writeMember")} hint={t("admin.writeMemberHint")}>
              <Select {...form.register("writeMember")}>
                <option value="">{t("admin.none")}</option>
                {hostedMembers.map((m) => (
                  <option key={m} value={m}>
                    {m}
                  </option>
                ))}
              </Select>
            </Field>
          </CardContent>
        </Card>
      ) : null}
      <ErrorMessage error={save.error} />
      <div className="flex gap-2">
        <Button type="submit" disabled={save.isPending}>
          {t("common.save")}
        </Button>
        <Button variant="outline" onClick={() => navigate("/admin/repositories")}>
          {t("common.cancel")}
        </Button>
      </div>
    </form>
  );
}

export function NewRepositoryPage() {
  const { t } = useTranslation();
  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader title={t("admin.newRepository")} />
      <RepositoryForm />
    </div>
  );
}

export function EditRepositoryPage() {
  const { t } = useTranslation();
  const { name = "" } = useParams();
  const { data, isPending, error } = useRepository(name);
  if (isPending) return <Loading />;
  if (!data) return <ErrorMessage error={error} />;
  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader title={t("admin.editRepository", { name })} />
      <div className="grid gap-6">
        <RepositoryForm existing={data} />
        <RepositoryMigrationCard repository={data} />
      </div>
    </div>
  );
}
