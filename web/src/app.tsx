import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { createBrowserRouter, RouterProvider, type RouteObject } from "react-router";

import { ApiError } from "@/api/client";
import { RequireSession } from "@/components/guards";
import { AdminLayout, Layout } from "@/components/layout";
import { Empty } from "@/components/page";
import { AdminAuditPage } from "@/pages/admin-audit";
import { AdminCleanupPage } from "@/pages/admin-cleanup";
import { AdminGrantsPage } from "@/pages/admin-grants";
import { AdminJobsPage } from "@/pages/admin-jobs";
import { AdminMigrationPage } from "@/pages/admin-migration";
import { AdminMigrationsPage, NewMigrationPage } from "@/pages/admin-migrations";
import { AdminOverviewPage } from "@/pages/admin-overview";
import { AdminRepositoriesPage } from "@/pages/admin-repositories";
import { EditRepositoryPage, NewRepositoryPage } from "@/pages/admin-repository-form";
import { AdminUsersPage } from "@/pages/admin-users";
import { AdminWebhooksPage } from "@/pages/admin-webhooks";
import { ComponentPage } from "@/pages/component";
import { ComponentVersionPage } from "@/pages/component-version";
import { FormatGuidePage, GuideOverviewPage } from "@/pages/guide";
import { HomePage } from "@/pages/home";
import { LoginPage } from "@/pages/login";
import { NamespacesPage } from "@/pages/namespaces";
import { PasswordPage } from "@/pages/password";
import { RecycleBinPage } from "@/pages/recycle-bin";
import { RepositoriesPage } from "@/pages/repositories";
import { RepositoryPage } from "@/pages/repository";
import { SearchPage } from "@/pages/search";
import { TokensPage } from "@/pages/tokens";
import { UploadPage } from "@/pages/upload";

function NotFound() {
  const { t } = useTranslation();
  return <Empty>{t("errors.not_found")}</Empty>;
}

export const routes: RouteObject[] = [
  {
    element: <Layout />,
    children: [
      { index: true, element: <HomePage /> },
      { path: "login", element: <LoginPage /> },
      {
        path: "password",
        element: (
          <RequireSession>
            <PasswordPage />
          </RequireSession>
        ),
      },
      { path: "repositories", element: <RepositoriesPage /> },
      { path: "repositories/:name", element: <RepositoryPage /> },
      { path: "search", element: <SearchPage /> },
      { path: "guide", element: <GuideOverviewPage /> },
      { path: "guide/:format", element: <FormatGuidePage /> },
      { path: "components/:id", element: <ComponentPage /> },
      { path: "components/:id/versions/:version", element: <ComponentVersionPage /> },
      {
        path: "upload",
        element: (
          <RequireSession>
            <UploadPage />
          </RequireSession>
        ),
      },
      {
        path: "tokens",
        element: (
          <RequireSession>
            <TokensPage />
          </RequireSession>
        ),
      },
      {
        path: "recycle-bin",
        element: (
          <RequireSession>
            <RecycleBinPage />
          </RequireSession>
        ),
      },
      {
        path: "namespaces",
        element: (
          <RequireSession>
            <NamespacesPage />
          </RequireSession>
        ),
      },
      {
        path: "admin",
        element: (
          <RequireSession admin>
            <AdminLayout />
          </RequireSession>
        ),
        children: [
          { index: true, element: <AdminOverviewPage /> },
          { path: "repositories", element: <AdminRepositoriesPage /> },
          { path: "repositories/new", element: <NewRepositoryPage /> },
          { path: "repositories/:name/edit", element: <EditRepositoryPage /> },
          { path: "repositories/:name/cleanup", element: <AdminCleanupPage /> },
          { path: "users", element: <AdminUsersPage /> },
          { path: "grants", element: <AdminGrantsPage /> },
          { path: "webhooks", element: <AdminWebhooksPage /> },
          { path: "migrations", element: <AdminMigrationsPage /> },
          { path: "migrations/new", element: <NewMigrationPage /> },
          { path: "migrations/:id", element: <AdminMigrationPage /> },
          { path: "audit", element: <AdminAuditPage /> },
          { path: "jobs", element: <AdminJobsPage /> },
          { path: "recycle-bin", element: <RecycleBinPage /> },
        ],
      },
      { path: "*", element: <NotFound /> },
    ],
  },
];

export function createQueryClient(): QueryClient {
  const client: QueryClient = new QueryClient({
    defaultOptions: {
      queries: {
        retry: (count, error) => !(error instanceof ApiError && error.status < 500) && count < 2,
        refetchOnWindowFocus: false,
      },
    },
  });
  client.getQueryCache().config.onError = (error) => {
    if (
      error instanceof ApiError &&
      error.code === "password_change_required" &&
      window.location.pathname !== "/password"
    ) {
      void client.invalidateQueries({ queryKey: ["session"] });
    }
  };
  return client;
}

export function App({ client = createQueryClient() }: { client?: QueryClient }) {
  const router = createBrowserRouter(routes);
  return (
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  );
}
