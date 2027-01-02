import { ArrowDown, ArrowUp, X } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";

import type { Repository, RepositoryInput } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { Field, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Select, Textarea } from "@/components/ui/input";
import { splitList } from "@/features/admin";
import { useRepositories, useRepository, useSaveRepository } from "@/features/repositories";
import { useSystemInfo } from "@/features/session";
import { defaultFormat, formatNames, formatOf, settingsValues } from "@/formats";
import type { SettingsValues } from "@/formats/types";
import { RepositoryMigrationCard } from "@/pages/admin-repository-migration";

type Values = {
  name: string;
  format: string;
  type: "hosted" | "proxy" | "group";
  visibility: "public" | "hidden" | "private";
  description: string;
  writePolicy: "deny_redeploy" | "allow_redeploy" | "read_only";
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
  writeMember: string;
  sameNameShield: "" | "on" | "off";
  shieldExceptions: string;
  settings: Record<string, SettingsValues>;
};

const MIB = 1024 * 1024;

function shieldValue(on: boolean | undefined): Values["sameNameShield"] {
  if (on === undefined) return "";
  return on ? "on" : "off";
}

export function toValues(r?: Repository): Values {
  return {
    name: r?.name ?? "",
    format: r?.format ?? defaultFormat,
    type: r?.type ?? "hosted",
    visibility: r?.visibility ?? "public",
    description: r?.description ?? "",
    writePolicy: r?.write_policy ?? "deny_redeploy",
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
    writeMember: r?.write_member ?? "",
    sameNameShield: shieldValue(r?.same_name_shield),
    shieldExceptions: (r?.same_name_shield_exceptions ?? []).join("\n"),
    settings: settingsValues(r?.settings),
  };
}

export function defaultGroups(format: string, repos: Repository[] | undefined): string[] {
  const groups = (repos ?? []).filter((r) => r.format === format && r.type === "group");
  const preferred = formatOf(format).guide?.defaults.install;
  if (preferred && groups.some((g) => g.name === preferred)) return [preferred];
  return groups.length === 1 && groups[0] ? [groups[0].name] : [];
}

export function toInput(v: Values, members: string[], groups: string[] = []): RepositoryInput {
  const base: RepositoryInput = {
    name: v.name.trim(),
    format: v.format,
    type: v.type,
    visibility: v.visibility,
    description: v.description.trim(),
  };
  if (v.type !== "group" && groups.length) base.groups = groups;
  const settings = formatOf(v.format).settings?.toSettings(v.settings[v.format] ?? {}, v.type);
  if (settings) base.settings = settings;
  if (v.type === "hosted") {
    return {
      ...base,
      write_policy: v.writePolicy,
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
    };
  }
  return {
    ...base,
    members,
    write_member: v.writeMember || undefined,
    same_name_shield: v.sameNameShield === "" ? undefined : v.sameNameShield === "on",
    same_name_shield_exceptions: splitList(v.shieldExceptions),
  };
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

function GroupsPicker({
  groups,
  value,
  onChange,
}: {
  groups: Repository[];
  value: string[];
  onChange: (v: string[]) => void;
}) {
  const { t } = useTranslation();
  return (
    <fieldset className="grid gap-1.5 sm:col-span-2">
      <legend className="mb-1.5 text-sm font-medium">{t("admin.joinGroups")}</legend>
      {groups.length ? (
        groups.map((g) => (
          <Label key={g.name}>
            <input
              type="checkbox"
              checked={value.includes(g.name)}
              onChange={(e) =>
                onChange(e.target.checked ? [...value, g.name] : value.filter((n) => n !== g.name))
              }
            />
            {g.name}
          </Label>
        ))
      ) : (
        <span className="text-sm text-muted-foreground">{t("admin.noGroups")}</span>
      )}
      <span className="text-xs text-muted-foreground">{t("admin.joinGroupsHint")}</span>
    </fieldset>
  );
}

function MemberOf({ groups }: { groups: string[] }) {
  const { t } = useTranslation();
  return (
    <div className="grid gap-1.5 sm:col-span-2">
      <span className="text-sm font-medium">{t("admin.memberOf")}</span>
      {groups.length ? (
        <ul className="flex flex-wrap gap-2 text-sm">
          {groups.map((g) => (
            <li key={g}>
              <Link className="underline" to={`/admin/repositories/${encodeURIComponent(g)}/edit`}>
                {g}
              </Link>
            </li>
          ))}
        </ul>
      ) : (
        <span className="text-sm text-muted-foreground">{t("admin.memberOfNone")}</span>
      )}
    </div>
  );
}

function RepositoryForm({
  existing,
  onDirtyChange,
  onSaved,
}: {
  existing?: Repository;
  onDirtyChange?: (dirty: boolean) => void;
  onSaved?: () => void;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { data: info } = useSystemInfo();
  const repos = useRepositories();
  const save = useSaveRepository(existing?.name);
  const [members, setMembers] = useState<string[]>(existing?.members ?? []);
  const [joined, setJoined] = useState<Record<string, string[]>>({});
  const form = useForm<Values>({ defaultValues: toValues(existing) });
  const [type, format, authType] = useWatch({ control: form.control, name: ["type", "format", "authType"] });
  const editing = !!existing;
  const dirty = form.formState.isDirty || members.join("\n") !== (existing?.members ?? []).join("\n");
  useEffect(() => onDirtyChange?.(dirty), [dirty, onDirtyChange]);
  const groupsOfFormat = (repos.data ?? []).filter((r) => r.format === format && r.type === "group");
  const groups = joined[format] ?? defaultGroups(format, repos.data);
  const descriptor = formatOf(format);
  const SettingsFields = descriptor.settings?.Fields;
  const settingsField = (name: string) => form.register(`settings.${format}.${name}`);
  const candidates = (repos.data ?? []).filter((r) => r.format === format && r.name !== existing?.name);
  const hostedMembers = members.filter((m) =>
    repos.data ? candidates.find((c) => c.name === m)?.type === "hosted" : m === existing?.write_member,
  );

  const onSubmit = form.handleSubmit((v) =>
    save.mutate(toInput(v, members, editing ? [] : groups), {
      onSuccess: (repo) => {
        if (!onSaved) return navigate("/admin/repositories");
        form.reset(toValues(repo));
        setMembers(repo.members ?? []);
        onSaved();
      },
    }),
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
              {formatNames(info?.formats).map((f) => (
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
          <Field label={t("admin.description")} hint={t("admin.descriptionHint")}>
            <Input maxLength={500} {...form.register("description")} />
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
          {type !== "group" && !editing ? (
            <GroupsPicker
              groups={groupsOfFormat}
              value={groups}
              onChange={(v) => setJoined({ ...joined, [format]: v })}
            />
          ) : null}
          {type !== "group" && existing?.member_of ? <MemberOf groups={existing.member_of} /> : null}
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
            {SettingsFields ? <SettingsFields type="hosted" field={settingsField} /> : null}
            <Field label={t("admin.allowedNames")} hint={t(descriptor.allowedNamesHintKey)}>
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
                placeholder={descriptor.upstreamPlaceholder}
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
            {SettingsFields ? <SettingsFields type="proxy" field={settingsField} /> : null}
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
            <Field label={t("admin.sameNameShield")} hint={t("admin.sameNameShieldHint")}>
              <Select {...form.register("sameNameShield")}>
                <option value="">
                  {t(descriptor.sameNameShield ? "admin.shieldDefaultOn" : "admin.shieldDefaultOff")}
                </option>
                <option value="on">{t("admin.shieldOn")}</option>
                <option value="off">{t("admin.shieldOff")}</option>
              </Select>
            </Field>
            <Field label={t("admin.shieldExceptions")} hint={t("admin.shieldExceptionsHint")}>
              <Textarea rows={2} {...form.register("shieldExceptions")} />
            </Field>
            {SettingsFields ? <SettingsFields type="group" field={settingsField} /> : null}
          </CardContent>
        </Card>
      ) : null}
      <ErrorMessage error={save.error} />
      <div className="flex gap-2">
        <Button type="submit" disabled={save.isPending}>
          {editing ? t("admin.saveSettings") : t("common.save")}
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

type EditTab = "settings" | "migration";

export function EditRepositoryPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { name = "" } = useParams();
  const { data, isPending, error } = useRepository(name);
  const [tab, setTab] = useState<EditTab>("settings");
  const [dirty, setDirty] = useState<Record<EditTab, boolean>>({ settings: false, migration: false });
  const [pendingMigration, setPendingMigration] = useState(false);
  const settingsDirty = useCallback((d: boolean) => setDirty((cur) => ({ ...cur, settings: d })), []);
  const migrationDirty = useCallback((d: boolean) => setDirty((cur) => ({ ...cur, migration: d })), []);
  if (isPending) return <Loading />;
  if (!data) return <ErrorMessage error={error} />;
  const tabs: { id: EditTab; label: string }[] = [
    { id: "settings", label: t("admin.settingsTab") },
    { id: "migration", label: t("repositoryMigration.title") },
  ];
  return (
    <div className="mx-auto max-w-3xl">
      <PageHeader title={t("admin.editRepository", { name })} />
      <div
        role="tablist"
        aria-label={t("admin.editRepository", { name })}
        className="mb-4 flex gap-1 border-b"
      >
        {tabs.map((x) => (
          <button
            key={x.id}
            type="button"
            role="tab"
            id={`tab-${x.id}`}
            aria-controls={`panel-${x.id}`}
            aria-selected={tab === x.id}
            className={
              tab === x.id
                ? "-mb-px border-b-2 border-primary px-3 py-2 text-sm font-medium"
                : "px-3 py-2 text-sm text-muted-foreground"
            }
            onClick={() => setTab(x.id)}
          >
            {x.label}
            {dirty[x.id] ? (
              <span className="ml-1 text-amber-600" title={t("admin.unsaved")}>
                ●<span className="sr-only">{t("admin.unsaved")}</span>
              </span>
            ) : null}
          </button>
        ))}
      </div>
      {pendingMigration ? <Alert className="mb-4">{t("admin.settingsSavedMigrationPending")}</Alert> : null}
      <div role="tabpanel" id="panel-settings" aria-labelledby="tab-settings" hidden={tab !== "settings"}>
        <RepositoryForm
          existing={data}
          onDirtyChange={settingsDirty}
          onSaved={() => {
            if (!dirty.migration) return navigate("/admin/repositories");
            setPendingMigration(true);
            setTab("migration");
          }}
        />
      </div>
      <div role="tabpanel" id="panel-migration" aria-labelledby="tab-migration" hidden={tab !== "migration"}>
        <RepositoryMigrationCard repository={data} onDirtyChange={migrationDirty} />
      </div>
    </div>
  );
}
