import { useTranslation } from "react-i18next";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Loading, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useAudit } from "@/features/admin";
import { formatDate } from "@/lib/utils";

export function AdminAuditPage() {
  const { t, i18n } = useTranslation();
  const audit = useAudit();
  const items = audit.data?.pages.flatMap((p) => p.items) ?? [];
  return (
    <div>
      <PageHeader title={t("admin.audit")} />
      <ErrorMessage error={audit.error} />
      <Card className="py-2">
        <CardContent className="px-2">
          {audit.isPending ? (
            <Loading />
          ) : items.length === 0 ? (
            <Empty>{t("admin.noAudit")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("admin.time")}</TableHead>
                  <TableHead>{t("admin.actor")}</TableHead>
                  <TableHead>{t("admin.action")}</TableHead>
                  <TableHead>{t("admin.target")}</TableHead>
                  <TableHead>{t("admin.result")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((e) => (
                  <TableRow
                    key={`${e.occurred_at}-${e.actor}-${e.action}-${e.repository ?? ""}-${e.path ?? ""}`}
                  >
                    <TableCell className="whitespace-nowrap text-muted-foreground">
                      {formatDate(e.occurred_at, i18n.language)}
                    </TableCell>
                    <TableCell>
                      {e.actor}
                      {e.remote_addr ? (
                        <span className="ml-1 text-xs text-muted-foreground">{e.remote_addr}</span>
                      ) : null}
                    </TableCell>
                    <TableCell className="font-mono text-xs">{e.action}</TableCell>
                    <TableCell className="max-w-md truncate font-mono text-xs" title={e.path}>
                      {[e.repository, e.path].filter(Boolean).join(" / ")}
                    </TableCell>
                    <TableCell>
                      <Badge variant={e.result === "success" ? "outline" : "destructive"}>{e.result}</Badge>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          {audit.hasNextPage ? (
            <div className="my-3 text-center">
              <Button variant="outline" onClick={() => audit.fetchNextPage()}>
                {t("common.loadMore")}
              </Button>
            </div>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
