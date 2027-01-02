import { Eraser, Pencil, Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Loading, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useDeleteRepository, useRepositories } from "@/features/repositories";
import { formatBytes } from "@/lib/utils";
import { MigrationStateBadge } from "@/pages/admin-repository-migration";

export function AdminRepositoriesPage() {
  const { t } = useTranslation();
  const repos = useRepositories();
  const del = useDeleteRepository();
  return (
    <div>
      <PageHeader
        title={t("admin.repositories")}
        actions={
          <Link className={buttonVariants()} to="/admin/repositories/new">
            <Plus />
            {t("admin.newRepository")}
          </Link>
        }
      />
      <ErrorMessage error={repos.error ?? del.error} />
      <Card className="py-2">
        <CardContent className="px-2">
          {repos.isPending ? (
            <Loading />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("repositories.name")}</TableHead>
                  <TableHead>{t("repositories.type")}</TableHead>
                  <TableHead>{t("admin.visibility")}</TableHead>
                  <TableHead>{t("admin.bucket")}</TableHead>
                  <TableHead>{t("repositoryMigration.column")}</TableHead>
                  <TableHead>{t("jobs.contents")}</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {repos.data?.map((r) => (
                  <TableRow key={r.name}>
                    <TableCell className="font-medium">{r.name}</TableCell>
                    <TableCell>
                      <Badge variant="secondary">{t(`repositoryType.${r.type}`)}</Badge>
                    </TableCell>
                    <TableCell>{t(`visibility.${r.visibility}`)}</TableCell>
                    <TableCell className="font-mono text-xs">{r.bucket || "-"}</TableCell>
                    <TableCell>
                      <MigrationStateBadge state={r.migration_state} />
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {r.stats
                        ? t("jobs.contentsValue", {
                            packages: r.stats.packages,
                            count: r.stats.files,
                            size: formatBytes(r.stats.bytes),
                          })
                        : r.type === "hosted"
                          ? t("jobs.contentsPending")
                          : "-"}
                    </TableCell>
                    <TableCell className="text-right">
                      {r.type === "group" ? null : (
                        <Link
                          className={buttonVariants({ variant: "ghost", size: "icon" })}
                          aria-label={t("cleanup.link", { name: r.name })}
                          title={t("cleanup.link", { name: r.name })}
                          to={`/admin/repositories/${encodeURIComponent(r.name)}/cleanup`}
                        >
                          <Eraser />
                        </Link>
                      )}
                      <Link
                        className={buttonVariants({ variant: "ghost", size: "icon" })}
                        aria-label={t("common.edit")}
                        to={`/admin/repositories/${encodeURIComponent(r.name)}/edit`}
                      >
                        <Pencil />
                      </Link>
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t("common.delete")}
                        onClick={() => {
                          if (window.confirm(t("admin.confirmDeleteRepository", { name: r.name })))
                            del.mutate(r.name);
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
    </div>
  );
}
