import { useEffect, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";

import type { Repository } from "@/api/client";
import { ErrorMessage } from "@/components/error-message";
import { Field } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import {
  MIGRATION_STATES,
  useSetRepositoryMigration,
  type MigrationState,
  type RepositoryMigrationInput,
} from "@/features/migrations";

type Values = {
  state: MigrationState;
  url: string;
  repository: string;
  username: string;
  password: string;
};

function toValues(r: Repository): Values {
  return {
    state: r.migration_state,
    url: r.nexus?.url ?? "",
    repository: r.nexus?.repository ?? "",
    username: r.nexus?.username ?? "",
    password: "",
  };
}

function toInput(v: Values): RepositoryMigrationInput {
  const url = v.url.trim();
  return {
    state: v.state,
    nexus: url
      ? {
          url,
          repository: v.repository.trim() || undefined,
          username: v.username.trim() || undefined,
          password: v.password || undefined,
        }
      : undefined,
  };
}

export function MigrationStateBadge({ state }: { state: MigrationState }) {
  const { t } = useTranslation();
  return (
    <Badge variant={state === "local" ? "outline" : state === "passthrough" ? "default" : "secondary"}>
      {t(`migrationState.${state}`)}
    </Badge>
  );
}

export function RepositoryMigrationCard({
  repository,
  onDirtyChange,
}: {
  repository: Repository;
  onDirtyChange?: (dirty: boolean) => void;
}) {
  const { t } = useTranslation();
  const save = useSetRepositoryMigration(repository.name);
  const [saved, setSaved] = useState(false);
  const form = useForm<Values>({ defaultValues: toValues(repository) });
  const state = useWatch({ control: form.control, name: "state" });
  const dirty = form.formState.isDirty;
  useEffect(() => onDirtyChange?.(dirty), [dirty, onDirtyChange]);
  const hosted = repository.type === "hosted";

  const onSubmit = form.handleSubmit((v) => {
    setSaved(false);
    save.mutate(toInput(v), {
      onSuccess: (repo) => {
        form.reset(toValues(repo));
        setSaved(true);
      },
    });
  });

  return (
    <form onSubmit={onSubmit} noValidate>
      <Card>
        <CardHeader className="flex-row items-center justify-between gap-4">
          <CardTitle>{t("repositoryMigration.title")}</CardTitle>
          <MigrationStateBadge state={repository.migration_state} />
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          <p className="text-sm text-muted-foreground sm:col-span-2">
            {t("repositoryMigration.description")}
          </p>
          <Field
            label={t("repositoryMigration.state")}
            hint={
              hosted ? t(`repositoryMigration.hints.${state}`) : t("repositoryMigration.dualReadHostedOnly")
            }
          >
            <Select {...form.register("state")}>
              {MIGRATION_STATES.map((s) => (
                <option key={s} value={s} disabled={s === "dual_read" && !hosted}>
                  {t(`migrationState.${s}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={t("repositoryMigration.url")}
            error={form.formState.errors.url ? t("repositoryMigration.urlRequired") : undefined}
          >
            <Input
              placeholder="https://nexus.example.com"
              {...form.register("url", {
                validate: (url, v) => v.state === "local" || url.trim() !== "",
              })}
            />
          </Field>
          <Field
            label={t("repositoryMigration.repository")}
            hint={t("repositoryMigration.repositoryHint", { name: repository.name })}
          >
            <Input placeholder={repository.name} {...form.register("repository")} />
          </Field>
          <Field label={t("repositoryMigration.username")}>
            <Input autoComplete="off" {...form.register("username")} />
          </Field>
          <Field
            label={t("repositoryMigration.password")}
            hint={t(
              repository.nexus?.has_password
                ? "repositoryMigration.passwordStored"
                : "repositoryMigration.passwordNone",
            )}
          >
            <Input type="password" autoComplete="new-password" {...form.register("password")} />
          </Field>
          <div className="grid gap-2 sm:col-span-2">
            <ErrorMessage error={save.error} />
            {saved ? <Alert variant="success">{t("repositoryMigration.saved")}</Alert> : null}
            <div>
              <Button type="submit" variant="outline" disabled={save.isPending}>
                {t("repositoryMigration.save")}
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>
    </form>
  );
}
