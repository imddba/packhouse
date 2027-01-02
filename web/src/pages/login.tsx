import { zodResolver } from "@hookform/resolvers/zod";
import { Boxes, LogIn } from "lucide-react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router";
import { z } from "zod";

import { ErrorMessage } from "@/components/error-message";
import { Field, Loading } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { oidcLoginUrl, useLogin, useSystemInfo } from "@/features/session";

const schema = z.object({ username: z.string().trim().min(1), password: z.string().min(1) });
type Values = z.infer<typeof schema>;

export const LOGIN_ERRORS = [
  "oidc_disabled",
  "oidc_unavailable",
  "oidc_denied",
  "oidc_failed",
  "account_conflict",
  "account_disabled",
] as const;

export function safeNext(next: string | null): string {
  return next && next.startsWith("/") && !next.startsWith("//") && !next.startsWith("/\\") ? next : "/";
}

function LocalLoginForm({ next }: { next: string }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const login = useLogin();
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { username: "", password: "" },
  });

  const onSubmit = form.handleSubmit((values) =>
    login.mutate(values, {
      onSuccess: (s) => navigate(s.must_change_password ? "/password" : next, { replace: true }),
    }),
  );

  return (
    <form className="grid gap-4" onSubmit={onSubmit} noValidate>
      <ErrorMessage error={login.error} context={{ operation: "login" }} />
      <Field label={t("login.username")} error={form.formState.errors.username && t("validation.required")}>
        <Input autoComplete="username" {...form.register("username")} />
      </Field>
      <Field label={t("login.password")} error={form.formState.errors.password && t("validation.required")}>
        <Input type="password" autoComplete="current-password" {...form.register("password")} />
      </Field>
      <Button type="submit" disabled={login.isPending}>
        {t("login.submit")}
      </Button>
    </form>
  );
}

export function LoginPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const info = useSystemInfo();
  const next = safeNext(params.get("next"));
  const error = params.get("error");
  const knownError = LOGIN_ERRORS.find((e) => e === error);
  const methods = info.data?.login_methods;
  const showSSO = !!methods?.oidc;
  const showLocal = !!methods?.local || params.get("local") === "1";

  return (
    <div className="mx-auto mt-12 max-w-sm">
      <Card>
        <CardHeader className="items-center text-center">
          <Boxes className="size-8 text-primary" />
          <CardTitle className="text-xl">{t("login.title")}</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-4">
          {error ? <Alert variant="destructive">{t(`login.errors.${knownError ?? "unknown"}`)}</Alert> : null}
          <ErrorMessage error={info.error} />
          {info.isPending ? <Loading /> : null}
          {showSSO ? (
            <a
              href={oidcLoginUrl(next)}
              className={buttonVariants({ variant: showLocal ? "outline" : "default" })}
            >
              <LogIn />
              {t("login.sso", { name: info.data?.oidc_display_name || "SSO" })}
            </a>
          ) : null}
          {showSSO && showLocal ? (
            <div className="flex items-center gap-2 text-xs text-muted-foreground">
              <span className="h-px flex-1 bg-border" />
              {t("login.or")}
              <span className="h-px flex-1 bg-border" />
            </div>
          ) : null}
          {showLocal ? <LocalLoginForm next={next} /> : null}
        </CardContent>
      </Card>
    </div>
  );
}
