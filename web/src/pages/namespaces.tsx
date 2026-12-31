import { zodResolver } from "@hookform/resolvers/zod";
import { Check, Send, Trash2, X } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useGroups } from "@/features/admin";
import {
  useApproveNamespace,
  useDeleteNamespace,
  useNamespaces,
  useRejectNamespace,
  useRequestNamespace,
  type NamespaceStatus,
} from "@/features/namespaces";
import { useSession } from "@/features/session";

const FORMATS = ["maven", "go"] as const;
const PLACEHOLDERS: Record<(typeof FORMATS)[number], string> = {
  maven: "com.company.team",
  go: "git.example.com/team/",
};

function RequestForm({ groups }: { groups: string[] }) {
  const { t } = useTranslation();
  const create = useRequestNamespace();
  const schema = z.object({
    format: z.enum(FORMATS),
    prefix: z.string().trim().min(1, t("validation.required")),
    ownerGroup: z.string().min(1, t("validation.required")),
  });
  type Values = z.input<typeof schema>;
  type Output = z.output<typeof schema>;
  const form = useForm<Values, unknown, Output>({
    resolver: zodResolver(schema),
    defaultValues: { format: "maven", prefix: "", ownerGroup: "" },
  });
  const format = useWatch({ control: form.control, name: "format" });
  const errors = form.formState.errors;

  const onSubmit = form.handleSubmit((v) =>
    create.mutate(
      { format: v.format, prefix: v.prefix, owner_group: v.ownerGroup },
      { onSuccess: () => form.reset({ format: v.format, prefix: "", ownerGroup: v.ownerGroup }) },
    ),
  );

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("namespaces.new")}</CardTitle>
      </CardHeader>
      <CardContent className="grid gap-4">
        {create.data ? (
          <Alert variant="success">
            {t(create.data.status === "approved" ? "namespaces.registered" : "namespaces.requested", {
              prefix: create.data.prefix,
            })}
          </Alert>
        ) : null}
        <form className="grid gap-4 md:grid-cols-3" onSubmit={onSubmit} noValidate>
          <Field label={t("namespaces.format")}>
            <Select {...form.register("format")}>
              {FORMATS.map((f) => (
                <option key={f} value={f}>
                  {t(`namespaces.formats.${f}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={t("namespaces.prefix")}
            hint={t(`namespaces.prefixHint.${format}`)}
            error={errors.prefix?.message}
          >
            <Input placeholder={PLACEHOLDERS[format]} {...form.register("prefix")} />
          </Field>
          <Field label={t("namespaces.ownerGroup")} error={errors.ownerGroup?.message}>
            <Select {...form.register("ownerGroup")}>
              <option value="">{t("namespaces.chooseGroup")}</option>
              {groups.map((g) => (
                <option key={g} value={g}>
                  {g}
                </option>
              ))}
            </Select>
          </Field>
          <div className="md:col-span-3">
            <ErrorMessage error={create.error} />
          </div>
          <div className="md:col-span-3">
            <Button type="submit" disabled={create.isPending}>
              <Send />
              {t("namespaces.submit")}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

export function NamespacesPage() {
  const { t } = useTranslation();
  const { data: session } = useSession();
  const admin = !!session?.admin;
  const allGroups = useGroups(admin);
  const [status, setStatus] = useState<NamespaceStatus | "">("");
  const namespaces = useNamespaces(status || undefined);
  const approve = useApproveNamespace();
  const reject = useRejectNamespace();
  const del = useDeleteNamespace();
  const busy = approve.isPending || reject.isPending || del.isPending;
  const groups = admin && allGroups.data?.length ? allGroups.data : (session?.groups ?? []);

  return (
    <div className="grid gap-6">
      <PageHeader title={t("namespaces.title")} description={t("namespaces.description")} />
      {groups.length ? <RequestForm groups={groups} /> : <Alert>{t("namespaces.noGroups")}</Alert>}
      <Card className="py-2">
        <CardContent className="grid gap-2 px-2">
          <div className="flex justify-end px-2 pt-2">
            <Select
              aria-label={t("namespaces.status")}
              className="w-40"
              value={status}
              onChange={(e) => setStatus(e.target.value as NamespaceStatus | "")}
            >
              <option value="">{t("namespaces.allStatuses")}</option>
              <option value="pending">{t("namespaceStatus.pending")}</option>
              <option value="approved">{t("namespaceStatus.approved")}</option>
            </Select>
          </div>
          <ErrorMessage error={namespaces.error ?? approve.error ?? reject.error ?? del.error} />
          {namespaces.isPending ? (
            <Loading />
          ) : !namespaces.data?.length ? (
            <Empty>{t("namespaces.empty")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("namespaces.format")}</TableHead>
                  <TableHead>{t("namespaces.prefix")}</TableHead>
                  <TableHead>{t("namespaces.ownerGroup")}</TableHead>
                  <TableHead>{t("namespaces.status")}</TableHead>
                  <TableHead>{t("namespaces.requestedBy")}</TableHead>
                  <TableHead>{t("namespaces.reviewedBy")}</TableHead>
                  {admin ? <TableHead /> : null}
                </TableRow>
              </TableHeader>
              <TableBody>
                {namespaces.data.map((ns) => (
                  <TableRow key={ns.id}>
                    <TableCell>
                      <Badge variant="secondary">{ns.format}</Badge>
                    </TableCell>
                    <TableCell className="font-mono text-xs">{ns.prefix}</TableCell>
                    <TableCell>{ns.owner_group}</TableCell>
                    <TableCell>
                      <Badge variant={ns.status === "approved" ? "default" : "outline"}>
                        {t(`namespaceStatus.${ns.status}`)}
                      </Badge>
                    </TableCell>
                    <TableCell>{ns.requested_by}</TableCell>
                    <TableCell>{ns.reviewed_by || "-"}</TableCell>
                    {admin ? (
                      <TableCell className="space-x-1 text-right whitespace-nowrap">
                        {ns.status === "pending" ? (
                          <>
                            <Button size="sm" disabled={busy} onClick={() => approve.mutate(ns.id)}>
                              <Check />
                              {t("namespaces.approve")}
                            </Button>
                            <Button
                              variant="outline"
                              size="sm"
                              disabled={busy}
                              onClick={() => {
                                if (window.confirm(t("namespaces.confirmReject", { prefix: ns.prefix })))
                                  reject.mutate(ns.id);
                              }}
                            >
                              <X />
                              {t("namespaces.reject")}
                            </Button>
                          </>
                        ) : null}
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={busy}
                          onClick={() => {
                            if (window.confirm(t("namespaces.confirmDelete", { prefix: ns.prefix })))
                              del.mutate(ns.id);
                          }}
                        >
                          <Trash2 />
                          {t("common.delete")}
                        </Button>
                      </TableCell>
                    ) : null}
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
