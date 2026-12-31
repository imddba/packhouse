import { zodResolver } from "@hookform/resolvers/zod";
import { Boxes } from "lucide-react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router";
import { z } from "zod";

import { ErrorMessage } from "@/components/error-message";
import { Field } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useLogin } from "@/features/session";

const schema = z.object({ username: z.string().trim().min(1), password: z.string().min(1) });
type Values = z.infer<typeof schema>;

export function safeNext(next: string | null): string {
  return next && next.startsWith("/") && !next.startsWith("//") ? next : "/";
}

export function LoginPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const login = useLogin();
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { username: "", password: "" },
  });

  const onSubmit = form.handleSubmit((values) =>
    login.mutate(values, {
      onSuccess: (s) =>
        navigate(s.must_change_password ? "/password" : safeNext(params.get("next")), { replace: true }),
    }),
  );

  return (
    <div className="mx-auto mt-12 max-w-sm">
      <Card>
        <CardHeader className="items-center text-center">
          <Boxes className="size-8 text-primary" />
          <CardTitle className="text-xl">{t("login.title")}</CardTitle>
        </CardHeader>
        <CardContent>
          <form className="grid gap-4" onSubmit={onSubmit} noValidate>
            <ErrorMessage error={login.error} />
            <Field
              label={t("login.username")}
              error={form.formState.errors.username && t("validation.required")}
            >
              <Input autoComplete="username" {...form.register("username")} />
            </Field>
            <Field
              label={t("login.password")}
              error={form.formState.errors.password && t("validation.required")}
            >
              <Input type="password" autoComplete="current-password" {...form.register("password")} />
            </Field>
            <Button type="submit" disabled={login.isPending}>
              {t("login.submit")}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
