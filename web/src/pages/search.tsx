import { Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Loading, PageHeader } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useSearch } from "@/features/components";
import { useRepositories } from "@/features/repositories";
import { formatDate } from "@/lib/utils";

export function SearchPage() {
  const { t, i18n } = useTranslation();
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const repository = params.get("repository") ?? "";
  const [draft, setDraft] = useState(q);
  const repos = useRepositories();
  const search = useSearch(q, repository);
  const items = search.data?.pages.flatMap((p) => p.items) ?? [];

  const update = (next: { q?: string; repository?: string }) => {
    const p = new URLSearchParams(params);
    for (const [k, v] of Object.entries(next)) {
      if (v) p.set(k, v);
      else p.delete(k);
    }
    setParams(p);
  };

  return (
    <div>
      <PageHeader title={t("search.title")} description={t("search.description")} />
      <form
        className="mb-6 flex flex-wrap gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          update({ q: draft.trim() });
        }}
      >
        <Input
          className="max-w-md flex-1"
          placeholder={t("search.placeholder")}
          aria-label={t("search.query")}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
        />
        <Select
          className="w-56"
          aria-label={t("search.repository")}
          value={repository}
          onChange={(e) => update({ repository: e.target.value })}
        >
          <option value="">{t("search.allRepositories")}</option>
          {repos.data
            ?.filter((r) => r.type !== "group")
            .map((r) => (
              <option key={r.name} value={r.name}>
                {r.name}
              </option>
            ))}
        </Select>
        <Button type="submit">
          <Search />
          {t("search.submit")}
        </Button>
      </form>
      <ErrorMessage error={search.error} />
      <Card className="py-2">
        <CardContent className="px-2">
          {search.isPending ? (
            <Loading />
          ) : items.length === 0 ? (
            <Empty>{t("search.empty")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("search.name")}</TableHead>
                  <TableHead>{t("search.latest")}</TableHead>
                  <TableHead>{t("search.versions")}</TableHead>
                  <TableHead>{t("search.repository")}</TableHead>
                  <TableHead>{t("search.updated")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((c) => (
                  <TableRow key={c.id}>
                    <TableCell className="font-medium">
                      <Link className="text-primary hover:underline" to={`/components/${c.id}`}>
                        {c.name}
                      </Link>
                    </TableCell>
                    <TableCell className="font-mono text-xs">{c.latest_version ?? "-"}</TableCell>
                    <TableCell className="tabular-nums">{c.version_count}</TableCell>
                    <TableCell>{c.repository}</TableCell>
                    <TableCell className="text-muted-foreground">
                      {formatDate(c.updated_at, i18n.language)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          {search.hasNextPage ? (
            <div className="my-3 text-center">
              <Button
                variant="outline"
                onClick={() => search.fetchNextPage()}
                disabled={search.isFetchingNextPage}
              >
                {t("common.loadMore")}
              </Button>
            </div>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
