import { zodResolver } from "@hookform/resolvers/zod";
import { Check, Send, Trash2, X } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import type { Schemas } from "@/api/client";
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
import { defaultFormat, formatOf, namespaceFormats } from "@/formats";

type Namespace = Schemas["Namespace"];

function namespaceConflicts(format: string, prefix: string, existing: Namespace[]) {
  const rules = formatOf(format).namespace;
  const wanted = prefix.trim();
  if (!rules || !wanted) return { exact: undefined, overlaps: [] };
  const path = rules.pathPrefix(wanted);
  const same = existing.filter((n) => n.format === format);
  const exact = same.find((n) => rules.pathPrefix(n.prefix) === path);
  const overlaps = same.filter((n) => {
    const other = rules.pathPrefix(n.prefix);
    return n !== exact && (other.startsWith(path) || path.startsWith(other));
  });
  return { exact, overlaps };
}

function ConflictHints({
  format,
  prefix,
  existing,
}: {
  format: string;
  prefix: string;
  existing: Namespace[];
}) {
  const { t } = useTranslation();
  const { exact, overlaps } = namespaceConflicts(format, prefix, existing);
  if (!exact && overlaps.length === 0) return null;
  return (
    <Alert variant={exact ? "destructive" : "default"} className="grid gap-1 md:col-span-3">
      {exact ? (
        <p>
          {t(exact.status === "approved" ? "namespaces.conflictApproved" : "namespaces.conflictPending", {
            prefix: exact.prefix,
            group: exact.owner_group,
          })}
        </p>
      ) : null}
      {overlaps.map((n) => (
        <p key={n.id}>
          {t(n.status === "approved" ? "namespaces.overlapApproved" : "namespaces.overlapPending", {
            prefix: n.prefix,
            group: n.owner_group,
          })}
        </p>
      ))}
    </Alert>
  );
}

function RequestForm({ groups, existing }: { groups: string[]; existing: Namespace[] }) {
  const { t } = useTranslation();
  const create = useRequestNamespace();
  const schema = z.object({
    format: z.string(),
    prefix: z.string().trim().min(1, t("validation.required")),
    ownerGroup: z.string().min(1, t("validation.required")),
  });
  type Values = z.input<typeof schema>;
  type Output = z.output<typeof schema>;
  const form = useForm<Values, unknown, Output>({
    resolver: zodResolver(schema),
    defaultValues: { format: defaultFormat, prefix: "", ownerGroup: "" },
  });
  const [format, prefix] = useWatch({ control: form.control, name: ["format", "prefix"] });
  const rules = formatOf(format).namespace;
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
              {namespaceFormats().map((f) => (
                <option key={f.name} value={f.name}>
                  {f.label}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={t("namespaces.prefix")}
            hint={rules ? t(rules.hintKey) : undefined}
            error={errors.prefix?.message}
          >
            <Input placeholder={rules?.placeholder} {...form.register("prefix")} />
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
          <ConflictHints format={format} prefix={prefix} existing={existing} />
          <div className="md:col-span-3">
            <ErrorMessage error={create.error} context={{ operation: "namespace" }} />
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
  const all = useNamespaces();
  const approve = useApproveNamespace();
  const reject = useRejectNamespace();
  const del = useDeleteNamespace();
  const busy = approve.isPending || reject.isPending || del.isPending;
  const groups = admin && allGroups.data?.length ? allGroups.data : (session?.groups ?? []);

  return (
    <div className="grid gap-6">
      <PageHeader title={t("namespaces.title")} description={t("namespaces.description")} />
      {groups.length ? (
        <RequestForm groups={groups} existing={all.data ?? []} />
      ) : (
        <Alert>{t("namespaces.noGroups")}</Alert>
      )}
      <Card className="py-2">
        <CardContent className="grid gap-2 px-2">
          <div className="flex flex-wrap items-center justify-between gap-2 px-2 pt-2">
            <div>
              <h2 className="font-semibold">{t("namespaces.listTitle")}</h2>
              <p className="text-xs text-muted-foreground">{t("namespaces.listHint")}</p>
            </div>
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
