import { useTranslation } from "react-i18next";
import { Link } from "react-router";

import { CopyButton } from "@/components/copy-button";
import { ErrorMessage } from "@/components/error-message";
import { Empty, Loading, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useRepositories } from "@/features/repositories";
import { formatOf } from "@/formats";

export function RepositoriesPage() {
  const { t } = useTranslation();
  const { data, isPending, error } = useRepositories();
  return (
    <div>
      <PageHeader title={t("repositories.title")} description={t("repositories.description")} />
      <ErrorMessage error={error} />
      <Card className="py-2">
        <CardContent className="px-2">
          {isPending ? (
            <Loading />
          ) : !data?.length ? (
            <Empty>{t("repositories.empty")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("repositories.name")}</TableHead>
                  <TableHead>{t("repositories.format")}</TableHead>
                  <TableHead>{t("repositories.type")}</TableHead>
                  <TableHead>{t("repositories.policy")}</TableHead>
                  <TableHead>{t("repositories.url")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.map((r) => {
                  const policy = formatOf(r.format).policyKey?.(r);
                  return (
                    <TableRow key={r.name}>
                      <TableCell className="font-medium">
                        <Link
                          className="text-primary hover:underline"
                          to={`/repositories/${encodeURIComponent(r.name)}`}
                        >
                          {r.name}
                        </Link>
                      </TableCell>
                      <TableCell>{r.format}</TableCell>
                      <TableCell>
                        <Badge variant="secondary">{t(`repositoryType.${r.type}`)}</Badge>
                      </TableCell>
                      <TableCell className="text-muted-foreground">{policy ? t(policy) : "-"}</TableCell>
                      <TableCell>
                        <div className="flex items-center gap-1">
                          <code className="truncate font-mono text-xs">{r.url}</code>
                          <CopyButton value={r.url} />
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
