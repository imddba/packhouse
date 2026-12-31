import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Navigate, useLocation } from "react-router";

import { Empty, Loading } from "@/components/page";
import { useSession } from "@/features/session";

export function RequireSession({ children, admin = false }: { children: ReactNode; admin?: boolean }) {
  const { t } = useTranslation();
  const { data: session, isPending } = useSession();
  const location = useLocation();
  if (isPending) return <Loading />;
  if (!session) {
    return <Navigate to={`/login?next=${encodeURIComponent(location.pathname + location.search)}`} replace />;
  }
  if (session.must_change_password && location.pathname !== "/password") {
    return <Navigate to="/password" replace />;
  }
  if (admin && !session.admin) return <Empty>{t("errors.forbidden")}</Empty>;
  return <>{children}</>;
}

export function PasswordGate({ children }: { children: ReactNode }) {
  const { data: session } = useSession();
  const location = useLocation();
  if (session?.must_change_password && location.pathname !== "/password" && location.pathname !== "/login") {
    return <Navigate to="/password" replace />;
  }
  return <>{children}</>;
}
