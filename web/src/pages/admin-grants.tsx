import { Plus, Trash2 } from "lucide-react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";

import type { GrantInput } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useCreateGrant, useDeleteGrant, useGrants, useGroups } from "@/features/admin";
import { useRepositories } from "@/features/repositories";

type Values = {
  subjectType: "group" | "user";
  subject: string;
  repository: string;
  pathPrefix: string;
  action: GrantInput["action"];
};

export function AdminGrantsPage() {
  const { t } = useTranslation();
  const grants = useGrants();
  const groups = useGroups();
  const repos = useRepositories();
  const create = useCreateGrant();
  const del = useDeleteGrant();
  const form = useForm<Values>({
    defaultValues: { subjectType: "group", subject: "", repository: "", pathPrefix: "", action: "read" },
  });

  const onSubmit = form.handleSubmit((v) =>
    create.mutate(
      {
        subject_type: v.subjectType,
        subject: v.subject.trim(),
        repository: v.repository || undefined,
        path_prefix: v.pathPrefix.trim() || undefined,
        action: v.action,
      },
      { onSuccess: () => form.reset() },
    ),
  );

  return (
    <div className="grid gap-6">
      <PageHeader title={t("admin.grants")} description={t("admin.grantsDescription")} />
      <Card>
        <CardHeader>
          <CardTitle>{t("admin.newGrant")}</CardTitle>
        </CardHeader>
        <CardContent>
          <form className="grid gap-4 md:grid-cols-3" onSubmit={onSubmit} noValidate>
            <Field label={t("admin.subjectType")}>
              <Select {...form.register("subjectType")}>
                <option value="group">{t("admin.subjectGroup")}</option>
                <option value="user">{t("admin.subjectUser")}</option>
              </Select>
            </Field>
            <Field label={t("admin.subject")}>
              <Input list="known-groups" {...form.register("subject", { required: true })} />
              <datalist id="known-groups">
                {groups.data?.map((g) => (
                  <option key={g} value={g}>
                    {g}
                  </option>
                ))}
              </datalist>
            </Field>
            <Field label={t("admin.action")}>
              <Select {...form.register("action")}>
                {(["read", "write", "delete", "admin"] as const).map((a) => (
                  <option key={a} value={a}>
                    {t(`scopes.${a}`)}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t("search.repository")}>
              <Select {...form.register("repository")}>
                <option value="">{t("admin.allRepositories")}</option>
                {repos.data?.map((r) => (
                  <option key={r.name} value={r.name}>
                    {r.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t("admin.pathPrefix")} hint={t("admin.pathPrefixHint")}>
              <Input placeholder="com/company/team/" {...form.register("pathPrefix")} />
            </Field>
            <div className="flex items-end">
              <Button type="submit" disabled={create.isPending}>
                <Plus />
                {t("admin.createGrant")}
              </Button>
            </div>
            <div className="md:col-span-3">
              <ErrorMessage error={create.error} />
            </div>
          </form>
        </CardContent>
      </Card>
      <Card className="py-2">
        <CardContent className="px-2">
          <ErrorMessage error={grants.error ?? del.error} />
          {grants.isPending ? (
            <Loading />
          ) : !grants.data?.length ? (
            <Empty>{t("admin.noGrants")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("admin.subject")}</TableHead>
                  <TableHead>{t("admin.action")}</TableHead>
                  <TableHead>{t("search.repository")}</TableHead>
                  <TableHead>{t("admin.pathPrefix")}</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {grants.data.map((g) => (
                  <TableRow key={g.id}>
                    <TableCell>
                      <span className="text-xs text-muted-foreground">
                        {t(g.subject_type === "group" ? "admin.subjectGroup" : "admin.subjectUser")}
                      </span>{" "}
                      <span className="font-medium">{g.subject}</span>
                    </TableCell>
                    <TableCell>
                      <Badge variant="secondary">{t(`scopes.${g.action}`)}</Badge>
                    </TableCell>
                    <TableCell>{g.repository || t("admin.allRepositories")}</TableCell>
                    <TableCell className="font-mono text-xs">{g.path_prefix || "/"}</TableCell>
                    <TableCell className="text-right">
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t("common.delete")}
                        onClick={() => {
                          if (window.confirm(t("admin.confirmDeleteGrant"))) del.mutate(g.id);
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
    </div>
  );
}
