import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { z } from "zod";

import { ErrorMessage } from "@/components/error-message";
import { Field, PageHeader } from "@/components/page";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useChangePassword, useSession, useSystemInfo } from "@/features/session";

export function PasswordPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { data: session } = useSession();
  const { data: info } = useSystemInfo();
  const change = useChangePassword();
  const min = info?.password_min_length ?? 12;
  const schema = z
    .object({
      current: z.string().min(1, t("validation.required")),
      next: z.string().min(min, t("validation.minLength", { count: min })),
      confirm: z.string(),
    })
    .refine((v) => v.next === v.confirm, { path: ["confirm"], message: t("password.mismatch") });
  type Values = z.infer<typeof schema>;
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { current: "", next: "", confirm: "" },
  });
  const errors = form.formState.errors;

  const onSubmit = form.handleSubmit((v) =>
    change.mutate(
      { current_password: v.current, new_password: v.next },
      { onSuccess: () => navigate("/", { replace: true }) },
    ),
  );

  return (
    <div className="mx-auto max-w-md">
      <PageHeader title={t("password.title")} />
      {session?.must_change_password ? <Alert className="mb-4">{t("password.required")}</Alert> : null}
      <Card>
        <CardContent>
          <form className="grid gap-4" onSubmit={onSubmit} noValidate>
            <ErrorMessage error={change.error} context={{ operation: "password" }} />
            <Field label={t("password.current")} error={errors.current?.message}>
              <Input type="password" autoComplete="current-password" {...form.register("current")} />
            </Field>
            <Field label={t("password.new")} error={errors.next?.message}>
              <Input type="password" autoComplete="new-password" {...form.register("next")} />
            </Field>
            <Field label={t("password.confirm")} error={errors.confirm?.message}>
              <Input type="password" autoComplete="new-password" {...form.register("confirm")} />
            </Field>
            <Button type="submit" disabled={change.isPending}>
              {t("password.submit")}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
