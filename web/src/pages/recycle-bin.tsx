import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import type { PurgeTarget } from "@/components/package-parts";
import { Empty, Loading, PageHeader } from "@/components/page";
import { PurgeDialog } from "@/components/purge-dialog";
import { RecycleBinTable } from "@/components/recycle-bin";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import { groupRecycleBin, useRecycleBin } from "@/features/lifecycle";
import type { PurgeResult } from "@/features/purge";
import { useRepositories } from "@/features/repositories";

export function RecycleBinPage() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const repository = params.get("repository") ?? "";
  const pkg = params.get("package") ?? "";
  const [text, setText] = useState(pkg);
  const repos = useRepositories();
  const bin = useRecycleBin({ repository, package: pkg });
  const groups = groupRecycleBin(bin.data?.pages.flatMap((p) => p.items) ?? []);
  const [target, setTarget] = useState<PurgeTarget | null>(null);
  const [purged, setPurged] = useState<PurgeResult | null>(null);
  const hosted = (repos.data ?? []).filter((r) => r.type === "hosted");
  const update = (key: string, value: string) => {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value);
    else next.delete(key);
    setParams(next, { replace: true });
  };
  return (
    <div className="grid gap-6">
      <PageHeader title={t("recycleBin.title")} description={t("recycleBin.description")} />
      <form
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          update("package", text.trim());
        }}
      >
        <label className="grid gap-1.5">
          <span className="text-sm font-medium">{t("recycleBin.repository")}</span>
          <Select className="w-56" value={repository} onChange={(e) => update("repository", e.target.value)}>
            <option value="">{t("recycleBin.allRepositories")}</option>
            {hosted.map((r) => (
              <option key={r.name} value={r.name}>
                {r.name}
              </option>
            ))}
          </Select>
        </label>
        <label className="grid gap-1.5">
          <span className="text-sm font-medium">{t("recycleBin.package")}</span>
          <Input className="w-64" value={text} onChange={(e) => setText(e.target.value)} />
        </label>
        <Button type="submit" variant="outline">
          {t("recycleBin.filter")}
        </Button>
      </form>
      {purged ? <Alert variant="success">{t("purge.done", { count: purged.files.length })}</Alert> : null}
      {target ? (
        <PurgeDialog
          title={target.title}
          request={target.request}
          confirmations={target.confirmations}
          onClose={() => setTarget(null)}
          onPurged={setPurged}
        />
      ) : null}
      <Card>
        <CardContent className="pt-6">
          <ErrorMessage error={bin.error} />
          {bin.isPending ? (
            <Loading />
          ) : groups.length === 0 ? (
            <Empty>{t("recycleBin.empty")}</Empty>
          ) : (
            <RecycleBinTable groups={groups} showPackage onPurge={setTarget} />
          )}
          {bin.hasNextPage ? (
            <div className="mt-4 text-center">
              <Button variant="outline" onClick={() => bin.fetchNextPage()} disabled={bin.isFetchingNextPage}>
                {t("common.loadMore")}
              </Button>
            </div>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
