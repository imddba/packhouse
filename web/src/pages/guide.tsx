import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, useLocation, useParams } from "react-router";

import type { Repository } from "@/api/client";
import { CodeBlock } from "@/components/copy-button";
import { Callout, GuideList, GuideSectionView, GuideText, guidePath } from "@/components/guide";
import { PageHeader } from "@/components/page";
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useRepositories } from "@/features/repositories";
import { useSystemInfo } from "@/features/session";
import { formatNames, formatOf } from "@/formats";
import type { FormatDescriptor, GuideProps } from "@/formats/types";
import { cn } from "@/lib/utils";

type Toc = { id: string; title: string }[];

const typeOrder: Record<Repository["type"], number> = { group: 0, hosted: 1, proxy: 2 };

function installCandidates(repos: Repository[]): Repository[] {
  return [...repos].sort((a, b) => typeOrder[a.type] - typeOrder[b.type] || a.name.localeCompare(b.name));
}

function publishCandidates(repos: Repository[]): Repository[] {
  return repos
    .filter(
      (r) =>
        (r.type === "hosted" && r.write_policy !== "read_only") || (r.type === "group" && !!r.write_member),
    )
    .sort((a, b) => typeOrder[b.type] - typeOrder[a.type] || a.name.localeCompare(b.name));
}

function placeholder(format: string, name: string, type: Repository["type"]): Repository {
  return {
    name,
    format,
    type,
    url: `${window.location.origin}/repository/${name}/`,
    visibility: "public",
    can_write: false,
    can_admin: false,
    migration_state: "local",
    created_at: "",
  };
}

function choose(candidates: Repository[], selected: string, preferred: string): Repository | undefined {
  return (
    candidates.find((r) => r.name === selected) ??
    candidates.find((r) => r.name === preferred) ??
    candidates[0]
  );
}

function useHashScroll(ready: boolean) {
  const { hash } = useLocation();
  useEffect(() => {
    if (!ready || !hash) return;
    document.getElementById(decodeURIComponent(hash.slice(1)))?.scrollIntoView?.({ block: "start" });
  }, [hash, ready]);
}

function navItem({ isActive }: { isActive: boolean }): string {
  return cn(
    "block rounded-md px-3 py-1.5 text-sm text-muted-foreground hover:bg-accent hover:text-accent-foreground",
    isActive && "bg-accent font-medium text-accent-foreground",
  );
}

function GuideShell({ toc, children }: { toc: Toc; children: ReactNode }) {
  const { t } = useTranslation();
  const { data: info } = useSystemInfo();
  return (
    <div className="grid gap-8 lg:grid-cols-[13rem_minmax(0,1fr)]">
      <aside className="lg:sticky lg:top-20 lg:self-start">
        <nav aria-label={t("guide.navLabel")} className="grid gap-1">
          <NavLink to="/guide" end className={navItem}>
            {t("guide.overviewNav")}
          </NavLink>
          {formatNames(info?.formats).map((name) => (
            <NavLink key={name} to={guidePath(name)} className={navItem}>
              {formatOf(name).label}
            </NavLink>
          ))}
        </nav>
        {toc.length > 0 ? (
          <nav aria-label={t("guide.tocLabel")} className="mt-6 grid gap-1 border-l pl-3">
            {toc.map((s) => (
              <Link
                key={s.id}
                to={`#${s.id}`}
                className="text-xs text-muted-foreground hover:text-foreground"
              >
                {s.title}
              </Link>
            ))}
          </nav>
        ) : null}
      </aside>
      <article className="grid min-w-0 content-start gap-10">{children}</article>
    </div>
  );
}

const overviewSections = [
  "repositories",
  "tokens",
  "namespaces",
  "immutability",
  "search",
  "readme",
  "help",
] as const;

function FormatCards() {
  const { t } = useTranslation();
  const { data: info } = useSystemInfo();
  return (
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
      {formatNames(info?.formats).map((name) => {
        const format = formatOf(name);
        return (
          <Link key={name} to={guidePath(name)} className="rounded-xl transition-shadow hover:shadow-md">
            <Card className="h-full">
              <CardHeader>
                <CardTitle>{format.label}</CardTitle>
                <CardDescription>{t(format.guide?.summaryKey ?? "guide.genericSummary")}</CardDescription>
              </CardHeader>
            </Card>
          </Link>
        );
      })}
    </div>
  );
}

export function GuideOverviewPage() {
  const { t } = useTranslation();
  useHashScroll(true);
  const toc: Toc = [
    { id: "formats", title: t("guide.overview.formats.title") },
    ...overviewSections.map((id) => ({ id, title: t(`guide.overview.${id}.title`) })),
  ];
  return (
    <GuideShell toc={toc}>
      <PageHeader title={t("guide.title")} description={t("guide.description")} />
      <GuideSectionView id="formats" title={t("guide.overview.formats.title")}>
        <GuideText k="guide.overview.formats.intro" />
        <FormatCards />
      </GuideSectionView>
      <GuideSectionView id="repositories" title={t("guide.overview.repositories.title")}>
        <GuideList k="guide.overview.repositories.items" />
        <Callout>
          <GuideText as="span" k="guide.overview.repositories.tip" />
        </Callout>
      </GuideSectionView>
      <GuideSectionView id="tokens" title={t("guide.overview.tokens.title")}>
        <GuideList k="guide.overview.tokens.items" />
        <Callout tone="warning">
          <GuideText as="span" k="guide.overview.tokens.warning" />
        </Callout>
      </GuideSectionView>
      <GuideSectionView id="namespaces" title={t("guide.overview.namespaces.title")}>
        <GuideText k="guide.overview.namespaces.intro" />
        <GuideList k="guide.overview.namespaces.items" />
      </GuideSectionView>
      <GuideSectionView id="immutability" title={t("guide.overview.immutability.title")}>
        <GuideList k="guide.overview.immutability.items" />
      </GuideSectionView>
      <GuideSectionView id="search" title={t("guide.overview.search.title")}>
        <GuideList k="guide.overview.search.items" />
      </GuideSectionView>
      <GuideSectionView id="readme" title={t("guide.overview.readme.title")}>
        <GuideList k="guide.overview.readme.items" />
      </GuideSectionView>
      <GuideSectionView id="help" title={t("guide.overview.help.title")}>
        <GuideList k="guide.overview.help.items" />
      </GuideSectionView>
    </GuideShell>
  );
}

function RepositoryPicker({
  label,
  candidates,
  value,
  onChange,
}: {
  label: string;
  candidates: Repository[];
  value: Repository;
  onChange: (name: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="grid gap-1.5">
      <label className="grid gap-1.5">
        <span className="text-sm font-medium">{label}</span>
        <select
          className="h-9 rounded-md border bg-card px-2 text-sm"
          value={value.name}
          disabled={candidates.length === 0}
          onChange={(e) => onChange(e.target.value)}
        >
          {candidates.length === 0 ? <option value={value.name}>{value.name}</option> : null}
          {candidates.map((r) => (
            <option key={r.name} value={r.name}>
              {r.name} ({t(`repositoryType.${r.type}`)})
            </option>
          ))}
        </select>
      </label>
      <CodeBlock code={value.url} />
    </div>
  );
}

function GenericGuide({ install }: GuideProps) {
  const { t } = useTranslation();
  return (
    <GuideSectionView id="install" title={t("guide.sections.install")}>
      <GuideText k="guide.generic.intro" />
      <CodeBlock code={install.url} />
      <GuideList k="guide.generic.items" />
    </GuideSectionView>
  );
}

function FormatGuide({ format, name }: { format: FormatDescriptor; name: string }) {
  const { t } = useTranslation();
  const repos = useRepositories();
  const own = (repos.data ?? []).filter((r) => r.format === name);
  const installs = installCandidates(own);
  const publishes = publishCandidates(own);
  const [installName, setInstall] = useState("");
  const [publishName, setPublish] = useState("");
  const defaults = format.guide?.defaults ?? { install: `${name}-group`, publish: `${name}-hosted` };
  const install =
    choose(installs, installName, defaults.install) ?? placeholder(name, defaults.install, "group");
  const publish =
    choose(publishes, publishName, defaults.publish) ?? placeholder(name, defaults.publish, "hosted");
  const sections = format.guide?.sections ?? [];
  useHashScroll(!repos.isPending);
  const toc: Toc = [
    { id: "repositories", title: t("guide.sections.repositories") },
    ...(sections.length
      ? sections.map((s) => ({ id: s.id, title: t(s.titleKey) }))
      : [{ id: "install", title: t("guide.sections.install") }]),
  ];
  const props: GuideProps = { install, publish, repositories: own };
  return (
    <GuideShell toc={toc}>
      <PageHeader
        title={t("guide.formatTitle", { label: format.label })}
        description={t(format.guide?.summaryKey ?? "guide.genericSummary")}
      />
      <GuideSectionView id="repositories" title={t("guide.sections.repositories")}>
        <GuideText k="guide.repositories.intro" />
        <div className="grid gap-4 md:grid-cols-2">
          <RepositoryPicker
            label={t("guide.repositories.install")}
            candidates={installs}
            value={install}
            onChange={setInstall}
          />
          <RepositoryPicker
            label={t("guide.repositories.publish")}
            candidates={publishes}
            value={publish}
            onChange={setPublish}
          />
        </div>
        {own.length === 0 && !repos.isPending ? (
          <Callout tone="warning">
            <GuideText as="span" k="guide.repositories.none" />
          </Callout>
        ) : null}
        <GuideList k="guide.repositories.items" />
      </GuideSectionView>
      {sections.length ? (
        sections.map(({ id, titleKey, Body }) => (
          <GuideSectionView key={id} id={id} title={t(titleKey)}>
            <Body {...props} />
          </GuideSectionView>
        ))
      ) : (
        <GenericGuide {...props} />
      )}
    </GuideShell>
  );
}

export function FormatGuidePage() {
  const { format: name = "" } = useParams();
  return <FormatGuide key={name} format={formatOf(name)} name={name} />;
}
