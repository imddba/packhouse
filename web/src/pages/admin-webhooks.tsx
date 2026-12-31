import { History, Plus, Send, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";

import { CopyButton } from "@/components/copy-button";
import { ErrorMessage } from "@/components/error-message";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useRepositories } from "@/features/repositories";
import {
  toWebhookInput,
  useCreateWebhook,
  useDeleteWebhook,
  useDeliveries,
  useTestWebhook,
  useUpdateWebhook,
  useWebhooks,
  WEBHOOK_EVENTS,
  type Webhook,
  type WebhookEventType,
} from "@/features/webhooks";
import { formatDate } from "@/lib/utils";

type Values = {
  name: string;
  url: string;
  secret: string;
  events: WebhookEventType[];
  repository: string;
  packagePattern: string;
};

function Deliveries({ hook, onClose }: { hook: Webhook; onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const deliveries = useDeliveries(hook.id);
  const items = deliveries.data?.pages.flatMap((p) => p.items) ?? [];
  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between">
        <CardTitle>{t("webhooks.deliveriesOf", { name: hook.name })}</CardTitle>
        <Button variant="outline" size="sm" onClick={onClose}>
          {t("webhooks.close")}
        </Button>
      </CardHeader>
      <CardContent>
        <ErrorMessage error={deliveries.error} />
        {deliveries.isPending ? (
          <Loading />
        ) : items.length === 0 ? (
          <Empty>{t("webhooks.noDeliveries")}</Empty>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("webhooks.time")}</TableHead>
                <TableHead>{t("webhooks.event")}</TableHead>
                <TableHead>{t("admin.status")}</TableHead>
                <TableHead>{t("webhooks.attempts")}</TableHead>
                <TableHead>{t("webhooks.response")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((d) => (
                <TableRow key={d.id}>
                  <TableCell className="text-muted-foreground">
                    {formatDate(d.created_at, i18n.language)}
                  </TableCell>
                  <TableCell className="font-mono text-xs">{d.event_type}</TableCell>
                  <TableCell>
                    <Badge
                      variant={
                        d.status === "failed"
                          ? "destructive"
                          : d.status === "succeeded"
                            ? "secondary"
                            : "outline"
                      }
                    >
                      {t(`webhooks.status.${d.status}`)}
                    </Badge>
                  </TableCell>
                  <TableCell className="tabular-nums">{d.attempts}</TableCell>
                  <TableCell className="text-xs">
                    {d.last_status_code ? `HTTP ${d.last_status_code}` : ""} {d.last_error ?? ""}
                    {d.status === "pending" && d.next_attempt_at ? (
                      <span className="block text-muted-foreground">
                        {t("webhooks.nextAttempt", { date: formatDate(d.next_attempt_at, i18n.language) })}
                      </span>
                    ) : null}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {deliveries.hasNextPage ? (
          <div className="mt-4 text-center">
            <Button
              variant="outline"
              onClick={() => deliveries.fetchNextPage()}
              disabled={deliveries.isFetchingNextPage}
            >
              {t("common.loadMore")}
            </Button>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

export function AdminWebhooksPage() {
  const { t } = useTranslation();
  const hooks = useWebhooks();
  const repos = useRepositories();
  const create = useCreateWebhook();
  const update = useUpdateWebhook();
  const del = useDeleteWebhook();
  const test = useTestWebhook();
  const [secret, setSecret] = useState<string | null>(null);
  const [history, setHistory] = useState<Webhook | null>(null);
  const form = useForm<Values>({
    defaultValues: {
      name: "",
      url: "",
      secret: "",
      events: ["asset.published"],
      repository: "",
      packagePattern: "",
    },
  });

  const onSubmit = form.handleSubmit((v) =>
    create.mutate(
      {
        name: v.name.trim(),
        url: v.url.trim(),
        secret: v.secret || undefined,
        events: v.events,
        repository: v.repository || undefined,
        package_pattern: v.packagePattern.trim() || undefined,
        enabled: true,
      },
      {
        onSuccess: (created) => {
          setSecret(created.secret);
          form.reset();
        },
      },
    ),
  );

  return (
    <div className="grid gap-6">
      <PageHeader title={t("webhooks.title")} description={t("webhooks.description")} />
      <Card>
        <CardHeader>
          <CardTitle>{t("webhooks.new")}</CardTitle>
        </CardHeader>
        <CardContent>
          <form className="grid gap-4 md:grid-cols-2" onSubmit={onSubmit} noValidate>
            <Field label={t("webhooks.name")}>
              <Input {...form.register("name", { required: true })} />
            </Field>
            <Field label={t("webhooks.url")}>
              <Input
                placeholder="https://hooks.example.com/packhouse"
                {...form.register("url", { required: true })}
              />
            </Field>
            <Field label={t("webhooks.secret")} hint={t("webhooks.secretHint")}>
              <Input type="password" autoComplete="new-password" {...form.register("secret")} />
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
            <Field label={t("webhooks.packagePattern")} hint={t("webhooks.packagePatternHint")}>
              <Input placeholder="com.company.*" {...form.register("packagePattern")} />
            </Field>
            <fieldset className="grid gap-2">
              <legend className="mb-1.5 text-sm font-medium">{t("webhooks.events")}</legend>
              {WEBHOOK_EVENTS.map((e) => (
                <Label key={e}>
                  <input type="checkbox" value={e} {...form.register("events", { required: true })} />
                  {t(`webhooks.eventTypes.${e}`)}
                </Label>
              ))}
            </fieldset>
            <div className="md:col-span-2">
              <Button type="submit" disabled={create.isPending}>
                <Plus />
                {t("webhooks.create")}
              </Button>
            </div>
            <div className="md:col-span-2">
              <ErrorMessage error={create.error} />
              {form.formState.errors.events ? (
                <Alert variant="destructive">{t("webhooks.eventsRequired")}</Alert>
              ) : null}
            </div>
          </form>
          {secret ? (
            <Alert variant="success" className="mt-4">
              <p>{t("webhooks.secretOnce")}</p>
              <span className="mt-2 flex items-center gap-2 font-mono text-xs">
                {secret}
                <CopyButton value={secret} />
              </span>
            </Alert>
          ) : null}
        </CardContent>
      </Card>
      <Card className="py-2">
        <CardContent className="px-2">
          <ErrorMessage error={hooks.error ?? del.error ?? update.error ?? test.error} />
          {test.data ? (
            <Alert variant={test.data.status === "succeeded" ? "success" : "destructive"} className="mb-2">
              {t(test.data.status === "succeeded" ? "webhooks.testOk" : "webhooks.testFailed", {
                result: test.data.last_status_code
                  ? `HTTP ${test.data.last_status_code}`
                  : (test.data.last_error ?? ""),
              })}
            </Alert>
          ) : null}
          {hooks.isPending ? (
            <Loading />
          ) : !hooks.data?.length ? (
            <Empty>{t("webhooks.empty")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("webhooks.name")}</TableHead>
                  <TableHead>{t("webhooks.events")}</TableHead>
                  <TableHead>{t("webhooks.filter")}</TableHead>
                  <TableHead>{t("admin.status")}</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {hooks.data.map((h) => (
                  <TableRow key={h.id}>
                    <TableCell>
                      <span className="font-medium">{h.name}</span>
                      <span className="block font-mono text-xs text-muted-foreground">{h.url}</span>
                    </TableCell>
                    <TableCell>
                      <span className="flex flex-wrap gap-1">
                        {h.events.map((e) => (
                          <Badge key={e} variant="outline">
                            {e}
                          </Badge>
                        ))}
                      </span>
                    </TableCell>
                    <TableCell className="text-xs">
                      {h.repository || t("admin.allRepositories")}
                      {h.package_pattern ? (
                        <span className="block font-mono">{h.package_pattern}</span>
                      ) : null}
                    </TableCell>
                    <TableCell>
                      <Badge variant={h.enabled ? "secondary" : "outline"}>
                        {t(h.enabled ? "webhooks.enabled" : "webhooks.disabled")}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-right whitespace-nowrap">
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() =>
                          update.mutate({ id: h.id, body: { ...toWebhookInput(h), enabled: !h.enabled } })
                        }
                      >
                        {t(h.enabled ? "admin.disable" : "admin.enable")}
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t("webhooks.test", { name: h.name })}
                        disabled={test.isPending}
                        onClick={() => test.mutate(h.id)}
                      >
                        <Send />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t("webhooks.deliveries", { name: h.name })}
                        onClick={() => setHistory(h)}
                      >
                        <History />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t("common.delete")}
                        onClick={() => {
                          if (window.confirm(t("webhooks.confirmDelete", { name: h.name }))) {
                            del.mutate(h.id, {
                              onSuccess: () => setHistory((cur) => (cur?.id === h.id ? null : cur)),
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
      {history ? <Deliveries hook={history} onClose={() => setHistory(null)} /> : null}
    </div>
  );
}
