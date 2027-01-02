import { Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Loading, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useSearch } from "@/features/components";
import { useRepositories } from "@/features/repositories";
import { useSystemInfo } from "@/features/session";
import { formatNames, formatOf } from "@/formats";
import { formatDate } from "@/lib/utils";

export function SearchPage() {
  const { t, i18n } = useTranslation();
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const repository = params.get("repository") ?? "";
  const format = params.get("format") ?? "";
  const sort = params.get("sort") ?? "";
  const [draft, setDraft] = useState(q);
  const repos = useRepositories();
  const { data: info } = useSystemInfo();
  const search = useSearch({ q, repository, format, sort });
  const items = search.data?.pages.flatMap((p) => p.items) ?? [];
  const proxy = repos.data?.find((r) => r.name === repository && r.type === "proxy");

  const update = (next: Partial<Record<"q" | "repository" | "format" | "sort", string>>) => {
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
            ?.filter((r) => !format || r.format === format)
            .map((r) => (
              <option key={r.name} value={r.name}>
                {r.type === "group" ? t("search.groupOption", { name: r.name }) : r.name}
              </option>
            ))}
        </Select>
        <Select
          className="w-36"
          aria-label={t("search.format")}
          value={format}
          onChange={(e) => update({ format: e.target.value })}
        >
          <option value="">{t("search.allFormats")}</option>
          {formatNames(info?.formats).map((f) => (
            <option key={f} value={f}>
              {formatOf(f).label}
            </option>
          ))}
        </Select>
        <Select
          className="w-40"
          aria-label={t("search.sort")}
          value={sort}
          onChange={(e) => update({ sort: e.target.value })}
        >
          <option value="">{t("search.sortRelevance")}</option>
          <option value="downloads">{t("search.sortDownloads")}</option>
        </Select>
        <Button type="submit">
          <Search />
          {t("search.submit")}
        </Button>
      </form>
      <p className="-mt-4 mb-6 text-sm text-muted-foreground">{t("search.scope")}</p>
      <ErrorMessage error={search.error} />
      <Card className="py-2">
        <CardContent className="px-2">
          {search.isPending ? (
            <Loading />
          ) : items.length === 0 && proxy ? (
            <Empty>
              {t("search.proxyEmpty", { name: proxy.name })}{" "}
              <Link className="underline" to={`/repositories/${encodeURIComponent(proxy.name)}`}>
                {t("search.browseRepository", { name: proxy.name })}
              </Link>
            </Empty>
          ) : items.length === 0 ? (
            <Empty>{t("search.empty")}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("search.name")}</TableHead>
                  <TableHead>{t("search.latest")}</TableHead>
                  <TableHead>{t("search.versions")}</TableHead>
                  <TableHead className="text-right">{t("search.downloads")}</TableHead>
                  <TableHead>{t("search.repository")}</TableHead>
                  <TableHead>{t("search.updated")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((c) => (
                  <TableRow key={c.id}>
                    <TableCell className="max-w-md">
                      <Link className="font-medium text-primary hover:underline" to={`/components/${c.id}`}>
                        {c.name}
                      </Link>
                      {c.description ? (
                        <p className="truncate text-xs text-muted-foreground" title={c.description}>
                          {c.description}
                        </p>
                      ) : null}
                    </TableCell>
                    <TableCell className="font-mono text-xs">{c.latest_version ?? "-"}</TableCell>
                    <TableCell className="tabular-nums">{c.version_count}</TableCell>
                    <TableCell className="text-right tabular-nums">{c.download_count}</TableCell>
                    <TableCell>
                      <span className="flex items-center gap-2">
                        {c.repository}
                        {c.cached ? <Badge variant="outline">{t("search.cached")}</Badge> : null}
                      </span>
                    </TableCell>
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
