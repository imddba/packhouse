import { File, Flame, Folder, Upload } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams, useSearchParams } from "react-router";

import type { Repository } from "@/api/client";
import { CodeBlock } from "@/components/copy-button";
import { ErrorMessage } from "@/components/error-message";
import { Empty, Loading, PageHeader } from "@/components/page";
import { PurgeDialog } from "@/components/purge-dialog";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { goEnvSnippet, goPublishSnippet, internalPrefixes, netrcSnippet } from "@/features/gomod";
import { distributionSnippet, settingsSnippet } from "@/features/maven";
import type { PurgeResult } from "@/features/purge";
import {
  uploadTargets,
  useBrowse,
  useRepositories,
  useRepository,
  versionPolicy,
} from "@/features/repositories";
import { useSession } from "@/features/session";
import { formatBytes, formatDate } from "@/lib/utils";

function Breadcrumbs({ repo, path }: { repo: string; path: string }) {
  const parts = path.split("/").filter(Boolean);
  return (
    <div className="flex flex-wrap items-center gap-1 font-mono text-sm">
      <Link className="text-primary hover:underline" to={`?path=`}>
        {repo}
      </Link>
      {parts.map((p, i) => (
        <span key={parts.slice(0, i + 1).join("/")} className="flex items-center gap-1">
          <span className="text-muted-foreground">/</span>
          <Link
            className="text-primary hover:underline"
            to={`?path=${encodeURIComponent(parts.slice(0, i + 1).join("/"))}`}
          >
            {p}
          </Link>
        </span>
      ))}
    </div>
  );
}

function GroupMembers({ repo }: { repo: Repository }) {
  const { t } = useTranslation();
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("browse.groupTitle")}</CardTitle>
        <CardDescription>{t("browse.groupHint")}</CardDescription>
      </CardHeader>
      <CardContent>
        <ol className="ml-4 list-decimal text-sm">
          {(repo.members ?? []).map((m) => (
            <li key={m}>
              <Link className="text-primary hover:underline" to={`/repositories/${m}`}>
                {m}
              </Link>
            </li>
          ))}
        </ol>
      </CardContent>
    </Card>
  );
}

function Browser({ repository }: { repository: Repository }) {
  const { t, i18n } = useTranslation();
  const repo = repository.name;
  const [params] = useSearchParams();
  const path = params.get("path") ?? "";
  const browse = useBrowse(repo, path);
  const entries = browse.data?.pages.flatMap((p) => p.items) ?? [];
  const canPurge = !!repository.can_admin && (repository.type === "hosted" || repository.type === "proxy");
  const [purging, setPurging] = useState<string | null>(null);
  const [purged, setPurged] = useState<PurgeResult | null>(null);
  return (
    <Card>
      <CardHeader>
        <Breadcrumbs repo={repo} path={path} />
      </CardHeader>
      <CardContent>
        {purged ? (
          <Alert variant="success" className="mb-4">
            {t(purged.denied ? "purge.doneDenied" : "purge.done", { count: purged.files.length })}
          </Alert>
        ) : null}
        {purging ? (
          <PurgeDialog
            title={t("purge.fileTitle", { name: purging })}
            request={{ repository: repo, target: "file", path: purging }}
            confirmations={[{ label: t("purge.path"), expected: purging }]}
            allowDeny={repository.type === "proxy"}
            onClose={() => setPurging(null)}
            onPurged={setPurged}
          />
        ) : null}
        <ErrorMessage error={browse.error} />
        {browse.isPending ? (
          <Loading />
        ) : entries.length === 0 ? (
          <Empty>{t("browse.empty")}</Empty>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("browse.name")}</TableHead>
                <TableHead className="text-right">{t("browse.size")}</TableHead>
                <TableHead>{t("browse.updated")}</TableHead>
                {canPurge ? <TableHead /> : null}
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((e) => (
                <TableRow key={e.path}>
                  <TableCell>
                    {e.is_dir ? (
                      <Link
                        className="flex items-center gap-2 text-primary hover:underline"
                        to={`?path=${encodeURIComponent(e.path)}`}
                      >
                        <Folder className="size-4" />
                        {e.name}/
                      </Link>
                    ) : (
                      <a
                        className="flex items-center gap-2 hover:underline"
                        href={e.asset?.download_url ?? `/repository/${repo}/${e.path}`}
                      >
                        <File className="size-4 text-muted-foreground" />
                        {e.name}
                      </a>
                    )}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {e.asset ? formatBytes(e.asset.size) : ""}
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {e.asset ? formatDate(e.asset.created_at, i18n.language) : ""}
                  </TableCell>
                  {canPurge ? (
                    <TableCell className="text-right">
                      {e.is_dir ? null : (
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={t("purge.file", { name: e.name })}
                          onClick={() => setPurging(e.path)}
                        >
                          <Flame className="text-destructive" />
                        </Button>
                      )}
                    </TableCell>
                  ) : null}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {browse.hasNextPage ? (
          <div className="mt-4 text-center">
            <Button
              variant="outline"
              onClick={() => browse.fetchNextPage()}
              disabled={browse.isFetchingNextPage}
            >
              {t("common.loadMore")}
            </Button>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function MavenSetup({ repo }: { repo: Repository }) {
  const { t } = useTranslation();
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("setup.title")}</CardTitle>
        <CardDescription>{t(repo.type === "hosted" ? "setup.deploy" : "setup.resolve")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-3">
        {repo.type === "hosted" ? (
          <CodeBlock code={distributionSnippet(repo.url, versionPolicy(repo) === "snapshot")} />
        ) : (
          <CodeBlock code={settingsSnippet(repo.url)} />
        )}
        <p className="text-xs text-muted-foreground">{t("setup.tokenHint")}</p>
      </CardContent>
    </Card>
  );
}

function GoSetup({ repo, canPublish }: { repo: Repository; canPublish: boolean }) {
  const { t } = useTranslation();
  const repos = useRepositories();
  const session = useSession();
  const prefixes = internalPrefixes(repo, repos.data);
  const group =
    repo.type === "group"
      ? undefined
      : repos.data?.find((r) => r.format === "go" && r.type === "group" && r.members?.includes(repo.name));
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("setup.title")}</CardTitle>
        <CardDescription>{t("setup.goResolve")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-3">
        <CodeBlock code={goEnvSnippet(repo.url, prefixes)} />
        {group ? (
          <p className="text-xs text-muted-foreground">
            {t("setup.goUseGroup", { name: group.name, url: group.url })}
          </p>
        ) : null}
        {prefixes.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t("setup.goPrefixPlaceholder")}</p>
        ) : null}
        <ul className="ml-4 list-disc text-xs text-muted-foreground">
          <li>{t("setup.goProxyOnly")}</li>
          <li>{t("setup.goNoPrivate")}</li>
        </ul>
        <p className="text-sm">{t("setup.goNetrc")}</p>
        <CodeBlock code={netrcSnippet(repo.url, session.data?.username ?? "token")} />
        {canPublish ? (
          <>
            <p className="text-sm">{t("setup.goPublish")}</p>
            <CodeBlock code={goPublishSnippet(repo.url)} />
          </>
        ) : null}
        <p className="text-xs text-muted-foreground">{t("setup.goTokenHint")}</p>
      </CardContent>
    </Card>
  );
}

export function RepositoryPage() {
  const { t } = useTranslation();
  const { name = "" } = useParams();
  const { data: repo, isPending, error } = useRepository(name);

  if (isPending) return <Loading />;
  if (!repo) return <ErrorMessage error={error} />;

  const canUpload = uploadTargets([repo]).length > 0;
  return (
    <div className="grid gap-6">
      <PageHeader
        title={repo.name}
        description={
          <span className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{repo.format}</Badge>
            <Badge variant="outline">{t(`repositoryType.${repo.type}`)}</Badge>
            {repo.type === "hosted" && versionPolicy(repo) ? (
              <Badge variant="outline">{t(`versionPolicy.${versionPolicy(repo)}`)}</Badge>
            ) : null}
            {repo.type === "hosted" && repo.upstream_name_check === false ? (
              <Badge variant="outline">{t("repositories.upstreamNameCheckOff")}</Badge>
            ) : null}
            {repo.type === "proxy" && repo.proxy ? <span>{repo.proxy.upstream_url}</span> : null}
            {repo.type === "group" && repo.members?.length ? <span>{repo.members.join(" → ")}</span> : null}
          </span>
        }
        actions={
          canUpload ? (
            <Link className={buttonVariants()} to={`/upload?repository=${encodeURIComponent(repo.name)}`}>
              <Upload />
              {t("nav.upload")}
            </Link>
          ) : null
        }
      />
      <div className="grid gap-6 lg:grid-cols-[1fr_24rem]">
        {repo.type === "group" ? <GroupMembers repo={repo} /> : <Browser repository={repo} />}
        {repo.format === "go" ? <GoSetup repo={repo} canPublish={canUpload} /> : <MavenSetup repo={repo} />}
      </div>
    </div>
  );
}
