import { zodResolver } from "@hookform/resolvers/zod";
import { KeyRound } from "lucide-react";
import { useEffect } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { z } from "zod";

import type { TokenScope } from "@/api/client";
import { CodeBlock } from "@/components/copy-button";
import { ErrorMessage } from "@/components/error-message";
import { guidePath } from "@/components/guide";
import { Empty, Field, Loading, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useRepositories } from "@/features/repositories";
import { useSession, useSystemInfo } from "@/features/session";
import { useCreateToken, useRevokeToken, useTokens } from "@/features/tokens";
import { formatNames, formatOf } from "@/formats";
import { formatDate } from "@/lib/utils";

const SCOPES: TokenScope[] = ["read", "write", "delete"];
const EXPIRY = [30, 90, 180, 365];

function TokenGuideLinks() {
  const { t } = useTranslation();
  const { data: info } = useSystemInfo();
  const guides = formatNames(info?.formats).flatMap((name) => {
    const credentials = formatOf(name).guide?.credentials;
    return credentials ? [{ name, credentials }] : [];
  });
  return (
    <ul className="grid gap-1 text-xs">
      {guides.map(({ name, credentials }) => (
        <li key={name}>
          <Link className="font-medium underline" to={guidePath(name, credentials.section)}>
            {formatOf(name).label}
          </Link>
          {" · "}
          {t(credentials.labelKey)}
        </li>
      ))}
    </ul>
  );
}

export function TokensPage() {
  const { t, i18n } = useTranslation();
  const { data: session } = useSession();
  const tokens = useTokens();
  const repos = useRepositories();
  const create = useCreateToken();
  const revoke = useRevokeToken();

  const schema = z.object({
    name: z.string().trim().min(1, t("validation.required")),
    scopes: z.array(z.enum(["read", "write", "delete"])).min(1, t("tokens.scopeRequired")),
    repositories: z.array(z.string()),
    expires: z.coerce.number<string>(),
    ownerGroup: z.string(),
  });
  type Values = z.input<typeof schema>;
  type Output = z.output<typeof schema>;
  const form = useForm<Values, unknown, Output>({
    resolver: zodResolver(schema),
    defaultValues: {
      name: "",
      scopes: ["read"],
      repositories: [],
      expires: String(Math.min(90, session?.personal_token_max_days ?? 90)),
      ownerGroup: "",
    },
  });
  const errors = form.formState.errors;
  const [ownerGroup, expires] = useWatch({ control: form.control, name: ["ownerGroup", "expires"] });
  const maxDays = ownerGroup ? 365 : (session?.personal_token_max_days ?? 365);
  const expiry = EXPIRY.filter((d) => d < maxDays).concat(maxDays);
  useEffect(() => {
    if (Number(expires) > maxDays) form.setValue("expires", String(maxDays));
  }, [expires, maxDays, form]);

  const onSubmit = form.handleSubmit((v) =>
    create.mutate(
      {
        name: v.name,
        scopes: v.scopes,
        repositories: v.repositories,
        expires_in_days: v.expires,
        owner_group: v.ownerGroup || undefined,
      },
      { onSuccess: () => form.reset() },
    ),
  );

  return (
    <div className="grid gap-6">
      <PageHeader title={t("tokens.title")} description={t("tokens.description")} />
      {create.data ? (
        <Alert variant="success" className="grid gap-2">
          <p className="font-medium">{t("tokens.created", { name: create.data.token.name })}</p>
          <CodeBlock code={create.data.secret} />
          <p className="text-xs">{t("tokens.usage")}</p>
          <TokenGuideLinks />
        </Alert>
      ) : null}
      <Card>
        <CardHeader>
          <CardTitle>{t("tokens.new")}</CardTitle>
        </CardHeader>
        <CardContent>
          <form className="grid gap-4 md:grid-cols-2" onSubmit={onSubmit} noValidate>
            <Field label={t("tokens.name")} error={errors.name?.message}>
              <Input placeholder="ci-build" {...form.register("name")} />
            </Field>
            <Field label={t("tokens.expires")}>
              <Select {...form.register("expires")}>
                {expiry.map((d) => (
                  <option key={d} value={String(d)}>
                    {t("tokens.days", { count: d })}
                  </option>
                ))}
              </Select>
            </Field>
            <fieldset className="grid gap-2">
              <legend className="mb-1.5 text-sm font-medium">{t("tokens.scopes")}</legend>
              <div className="flex gap-4">
                {SCOPES.map((s) => (
                  <Label key={s}>
                    <input type="checkbox" value={s} {...form.register("scopes")} />
                    {t(`scopes.${s}`)}
                  </Label>
                ))}
              </div>
              {errors.scopes ? (
                <span className="text-xs text-destructive">{errors.scopes.message}</span>
              ) : null}
            </fieldset>
            {session?.groups.length ? (
              <Field label={t("tokens.ownerGroup")} hint={t("tokens.ownerGroupHint")}>
                <Select {...form.register("ownerGroup")}>
                  <option value="">{t("tokens.personal")}</option>
                  {session.groups.map((g) => (
                    <option key={g} value={g}>
                      {g}
                    </option>
                  ))}
                </Select>
              </Field>
            ) : null}
            <fieldset className="grid gap-2 md:col-span-2">
              <legend className="mb-1.5 text-sm font-medium">{t("tokens.repositories")}</legend>
              <div className="flex flex-wrap gap-x-4 gap-y-2">
                {repos.data?.map((r) => (
                  <Label key={r.name}>
                    <input type="checkbox" value={r.name} {...form.register("repositories")} />
                    {r.name}
                  </Label>
                ))}
              </div>
              <span className="text-xs text-muted-foreground">{t("tokens.repositoriesHint")}</span>
            </fieldset>
            <ErrorMessage error={create.error} context={{ operation: "token" }} />
            <div className="md:col-span-2">
              <Button type="submit" disabled={create.isPending}>
                <KeyRound />
                {t("tokens.create")}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>
      <Card className="py-2">
        <CardContent className="px-2">
          <ErrorMessage error={tokens.error ?? revoke.error} />
          {tokens.isPending ? (
            <Loading />
          ) : !tokens.data?.length ? (
            <Empty>{t("tokens.empty")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("tokens.name")}</TableHead>
                  <TableHead>{t("tokens.scopes")}</TableHead>
                  <TableHead>{t("tokens.repositories")}</TableHead>
                  <TableHead>{t("tokens.expiresAt")}</TableHead>
                  <TableHead>{t("tokens.lastUsed")}</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {tokens.data.map((tok) => (
                  <TableRow key={tok.id}>
                    <TableCell>
                      <div className="font-medium">{tok.name}</div>
                      <div className="font-mono text-xs text-muted-foreground">
                        {tok.display_prefix}… {tok.owner_group ? `· ${tok.owner_group}` : ""}
                      </div>
                    </TableCell>
                    <TableCell className="space-x-1">
                      {tok.scopes.map((s) => (
                        <Badge key={s} variant="secondary">
                          {t(`scopes.${s}`)}
                        </Badge>
                      ))}
                    </TableCell>
                    <TableCell className="text-xs">
                      {tok.repositories.length ? tok.repositories.join(", ") : t("tokens.allRepositories")}
                    </TableCell>
                    <TableCell>{formatDate(tok.expires_at, i18n.language)}</TableCell>
                    <TableCell>{formatDate(tok.last_used_at, i18n.language)}</TableCell>
                    <TableCell className="text-right">
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={revoke.isPending}
                        onClick={() => {
                          if (window.confirm(t("tokens.confirmRevoke", { name: tok.name })))
                            revoke.mutate(tok.id);
                        }}
                      >
                        {t("tokens.revoke")}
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
