import { UserPlus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";

import type { User } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { Field, Loading, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import {
  splitList,
  useAuthSettings,
  useCreateUser,
  useResetPassword,
  useUpdateAuthSettings,
  useUpdateUser,
  useUsers,
} from "@/features/admin";
import { formatDate } from "@/lib/utils";
import { GroupsSection } from "@/pages/admin-groups";

type NewUser = { username: string; password: string; displayName: string; email: string; groups: string };

function LoginMethodsCard() {
  const { t } = useTranslation();
  const settings = useAuthSettings();
  const update = useUpdateAuthSettings();
  const [draft, setDraft] = useState<{ local: boolean; oidc: boolean } | null>(null);
  if (settings.isPending) return <Loading />;
  if (!settings.data) return <ErrorMessage error={settings.error} />;
  const current = settings.data.login_methods;
  const value = draft ?? current;
  const changed = value.local !== current.local || value.oidc !== current.oidc;
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("admin.loginMethods")}</CardTitle>
      </CardHeader>
      <CardContent className="grid gap-3">
        <p className="text-sm text-muted-foreground">{t("admin.loginMethodsHint")}</p>
        <div className="flex flex-wrap gap-6">
          <Label>
            <input
              type="checkbox"
              checked={value.local}
              onChange={(e) => setDraft({ ...value, local: e.target.checked })}
            />
            {t("admin.methodLocal")}
          </Label>
          <Label>
            <input
              type="checkbox"
              checked={value.oidc}
              disabled={!settings.data.oidc_configured}
              onChange={(e) => setDraft({ ...value, oidc: e.target.checked })}
            />
            {t("admin.methodOidc")}
          </Label>
        </div>
        {!settings.data.oidc_configured ? (
          <p className="text-xs text-muted-foreground">{t("admin.oidcNotConfigured")}</p>
        ) : null}
        {settings.data.emergency_admin ? (
          <p className="text-xs text-muted-foreground">
            {t("admin.emergencyAdmin", { name: settings.data.emergency_admin })}
          </p>
        ) : null}
        <ErrorMessage error={update.error} />
        <div>
          <Button
            size="sm"
            disabled={!changed || update.isPending}
            onClick={() => update.mutate(value, { onSuccess: () => setDraft(null) })}
          >
            {t("common.save")}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}

function UserRow({ user }: { user: User }) {
  const { t, i18n } = useTranslation();
  const update = useUpdateUser();
  const reset = useResetPassword();
  const disabled = user.status === "disabled";
  return (
    <TableRow>
      <TableCell>
        <div className="font-medium">{user.username}</div>
        <div className="text-xs text-muted-foreground">
          {[user.display_name, user.email].filter(Boolean).join(" · ")}
        </div>
      </TableCell>
      <TableCell>
        <Badge variant="outline">{t(`userSource.${user.source === "oidc" ? "oidc" : "local"}`)}</Badge>
      </TableCell>
      <TableCell className="space-x-1">
        {user.groups.map((g) => (
          <Badge key={g} variant="secondary">
            {g}
          </Badge>
        ))}
      </TableCell>
      <TableCell>
        <Badge variant={disabled ? "destructive" : "outline"}>{t(`userStatus.${user.status}`)}</Badge>
        {user.must_change_password ? (
          <span className="ml-2 text-xs text-muted-foreground">{t("admin.mustChange")}</span>
        ) : null}
      </TableCell>
      <TableCell className="text-muted-foreground">{formatDate(user.last_login_at, i18n.language)}</TableCell>
      <TableCell className="space-x-1 text-right whitespace-nowrap">
        {user.source === "local" ? (
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              const groups = window.prompt(t("admin.editGroups"), user.groups.join(", "));
              if (groups !== null) update.mutate({ id: user.id, body: { groups: splitList(groups) } });
            }}
          >
            {t("admin.groups")}
          </Button>
        ) : null}
        {user.source === "local" ? (
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              const password = window.prompt(t("admin.newPassword", { name: user.username }));
              if (password) reset.mutate({ id: user.id, password });
            }}
          >
            {t("admin.resetPassword")}
          </Button>
        ) : null}
        <Button
          variant="outline"
          size="sm"
          onClick={() => update.mutate({ id: user.id, body: { disabled: !disabled } })}
        >
          {disabled ? t("admin.enable") : t("admin.disable")}
        </Button>
        <ErrorMessage error={update.error ?? reset.error} />
        {reset.isSuccess ? (
          <span className="text-xs text-emerald-700">{t("admin.passwordReset")}</span>
        ) : null}
      </TableCell>
    </TableRow>
  );
}

export function AdminUsersPage() {
  const { t } = useTranslation();
  const [q, setQ] = useState("");
  const users = useUsers(q);
  const create = useCreateUser();
  const form = useForm<NewUser>({
    defaultValues: { username: "", password: "", displayName: "", email: "", groups: "" },
  });
  const items = users.data?.pages.flatMap((p) => p.items) ?? [];

  const onSubmit = form.handleSubmit((v) =>
    create.mutate(
      {
        username: v.username.trim(),
        password: v.password,
        display_name: v.displayName || undefined,
        email: v.email || undefined,
        groups: splitList(v.groups),
      },
      { onSuccess: () => form.reset() },
    ),
  );

  return (
    <div className="grid gap-6">
      <PageHeader title={t("admin.users")} />
      <LoginMethodsCard />
      <Card>
        <CardHeader>
          <CardTitle>{t("admin.newUser")}</CardTitle>
        </CardHeader>
        <CardContent>
          <form className="grid gap-4 md:grid-cols-3" onSubmit={onSubmit} noValidate>
            <Field label={t("login.username")}>
              <Input {...form.register("username", { required: true })} />
            </Field>
            <Field label={t("admin.initialPassword")} hint={t("admin.initialPasswordHint")}>
              <Input
                type="password"
                autoComplete="new-password"
                {...form.register("password", { required: true })}
              />
            </Field>
            <Field label={t("admin.groups")} hint={t("admin.groupsHint")}>
              <Input {...form.register("groups")} />
            </Field>
            <Field label={t("admin.displayName")}>
              <Input {...form.register("displayName")} />
            </Field>
            <Field label={t("admin.email")}>
              <Input type="email" {...form.register("email")} />
            </Field>
            <div className="flex items-end">
              <Button type="submit" disabled={create.isPending}>
                <UserPlus />
                {t("admin.createUser")}
              </Button>
            </div>
            <div className="md:col-span-3">
              <ErrorMessage error={create.error} />
            </div>
          </form>
        </CardContent>
      </Card>
      <Card className="py-2">
        <CardContent className="grid gap-2 px-2">
          <Input
            className="max-w-xs"
            aria-label={t("admin.filterUsers")}
            placeholder={t("admin.filterUsers")}
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
          <ErrorMessage error={users.error} />
          {users.isPending ? (
            <Loading />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("login.username")}</TableHead>
                  <TableHead>{t("admin.source")}</TableHead>
                  <TableHead>{t("admin.groups")}</TableHead>
                  <TableHead>{t("admin.status")}</TableHead>
                  <TableHead>{t("admin.lastLogin")}</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((u) => (
                  <UserRow key={u.id} user={u} />
                ))}
              </TableBody>
            </Table>
          )}
          {users.hasNextPage ? (
            <Button variant="outline" onClick={() => users.fetchNextPage()}>
              {t("common.loadMore")}
            </Button>
          ) : null}
        </CardContent>
      </Card>
      <GroupsSection />
    </div>
  );
}
