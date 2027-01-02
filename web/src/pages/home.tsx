import { ArrowRight, BookOpen, Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";

import { CopyButton } from "@/components/copy-button";
import { ErrorMessage } from "@/components/error-message";
import { guidePath } from "@/components/guide";
import { Empty, Loading } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useRecentComponents } from "@/features/components";
import { useRepositories } from "@/features/repositories";
import { useSystemInfo } from "@/features/session";
import { formatNames, formatOf, installRepository } from "@/formats";
import { formatDate } from "@/lib/utils";

const RECENT_LIMIT = 8;

function SearchBox() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [q, setQ] = useState("");
  return (
    <form
      className="mx-auto flex w-full max-w-2xl gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        const trimmed = q.trim();
        navigate(trimmed ? `/search?q=${encodeURIComponent(trimmed)}` : "/search");
      }}
    >
      <Input
        className="h-11 flex-1 text-base"
        placeholder={t("search.placeholder")}
        aria-label={t("search.query")}
        value={q}
        onChange={(e) => setQ(e.target.value)}
      />
      <Button type="submit" className="h-11">
        <Search />
        {t("search.submit")}
      </Button>
    </form>
  );
}

function GettingStarted() {
  const { t } = useTranslation();
  const { data: info } = useSystemInfo();
  const repos = useRepositories();
  return (
    <section aria-labelledby="home-start" className="grid gap-3">
      <h2 id="home-start" className="text-lg font-semibold">
        {t("home.start")}
      </h2>
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {formatNames(info?.formats).map((name) => {
          const format = formatOf(name);
          const install = installRepository(name, repos.data);
          return (
            <Card key={name} className="h-full">
              <CardHeader>
                <CardTitle>{format.label}</CardTitle>
                <CardDescription>{t(format.guide?.summaryKey ?? "guide.genericSummary")}</CardDescription>
              </CardHeader>
              <CardContent className="mt-auto grid gap-3">
                {install ? (
                  <div className="grid gap-1">
                    <span className="text-xs text-muted-foreground">
                      {t(install.type === "group" ? "home.recommended" : "home.repository", {
                        name: install.name,
                      })}
                    </span>
                    <div className="flex items-center gap-1 rounded-md bg-muted px-2 py-1">
                      <code className="min-w-0 flex-1 truncate font-mono text-xs">{install.url}</code>
                      <CopyButton value={install.url} ariaLabel={t("home.copyUrl", { name: install.name })} />
                    </div>
                  </div>
                ) : null}
                <Link
                  className="inline-flex items-center gap-1 text-sm font-medium text-primary hover:underline"
                  to={guidePath(name)}
                >
                  <BookOpen className="size-4" />
                  {t("home.openGuide", { format: format.label })}
                </Link>
              </CardContent>
            </Card>
          );
        })}
      </div>
    </section>
  );
}

function RecentPackages() {
  const { t, i18n } = useTranslation();
  const recent = useRecentComponents(RECENT_LIMIT);
  return (
    <section aria-labelledby="home-recent" className="grid gap-3">
      <div className="flex items-end justify-between gap-2">
        <h2 id="home-recent" className="text-lg font-semibold">
          {t("home.recent")}
        </h2>
        <Link className="inline-flex items-center gap-1 text-sm text-primary hover:underline" to="/search">
          {t("home.allPackages")}
          <ArrowRight className="size-4" />
        </Link>
      </div>
      <ErrorMessage error={recent.error} />
      <Card className="py-2">
        <CardContent className="px-2">
          {recent.isPending ? (
            <Loading />
          ) : !recent.data?.length ? (
            <Empty>{t("home.noRecent")}</Empty>
          ) : (
            <ul className="divide-y">
              {recent.data.map((c) => (
                <li key={c.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-2 py-2.5">
                  <Link
                    className="min-w-0 font-medium text-primary hover:underline"
                    to={`/components/${c.id}`}
                  >
                    {c.name}
                  </Link>
                  {c.latest_version ? <span className="font-mono text-xs">{c.latest_version}</span> : null}
                  <Badge variant="secondary">{formatOf(c.format).label}</Badge>
                  {c.cached ? <Badge variant="outline">{t("search.cached")}</Badge> : null}
                  <span className="text-xs text-muted-foreground">{c.repository}</span>
                  <span className="ml-auto text-xs text-muted-foreground">
                    {formatDate(c.updated_at, i18n.language)}
                  </span>
                  {c.description ? (
                    <p className="w-full truncate text-xs text-muted-foreground">{c.description}</p>
                  ) : null}
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
    </section>
  );
}

export function HomePage() {
  const { t } = useTranslation();
  return (
    <div className="grid gap-10">
      <section className="grid gap-4 pt-4 text-center sm:pt-8">
        <h1 className="text-3xl font-semibold tracking-tight">{t("home.title")}</h1>
        <p className="text-sm text-muted-foreground">{t("home.tagline")}</p>
        <SearchBox />
      </section>
      <GettingStarted />
      <RecentPackages />
    </div>
  );
}
