import { UserMinus, UserPlus, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";

import { ErrorMessage } from "@/components/error-message";
import { Empty, Loading } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useAddGroupMemberByName, useGroup, useGroupSummaries, useSetGroupMember } from "@/features/admin";

function GroupDetail({ name, onClose }: { name: string; onClose: () => void }) {
  const { t } = useTranslation();
  const group = useGroup(name);
  const setMember = useSetGroupMember();
  const add = useAddGroupMemberByName((username) => t("groups.userNotFound", { username }));
  const [username, setUsername] = useState("");
  const data = group.data;
  return (
    <Card>
      <CardHeader className="flex flex-row items-start justify-between gap-4">
        <div className="grid gap-1.5">
          <CardTitle className="flex items-center gap-2">
            <span className="font-mono">{name}</span>
            {data?.admin ? <Badge>{t("groups.adminGroup")}</Badge> : null}
          </CardTitle>
          <CardDescription>{t("groups.detailHint")}</CardDescription>
        </div>
        <Button variant="ghost" size="icon" aria-label={t("groups.close")} onClick={onClose}>
          <X />
        </Button>
      </CardHeader>
      <CardContent className="grid gap-6">
        <ErrorMessage error={group.error ?? setMember.error ?? add.error} />
        {!data ? (
          <Loading />
        ) : (
          <>
            <section className="grid gap-2">
              <h3 className="text-sm font-semibold">{t("groups.members")}</h3>
              <form
                className="flex max-w-md gap-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  const u = username.trim();
                  if (u) add.mutate({ group: name, username: u }, { onSuccess: () => setUsername("") });
                }}
              >
                <Input
                  aria-label={t("groups.addMember")}
                  placeholder={t("groups.addMemberPlaceholder")}
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                />
                <Button type="submit" variant="outline" disabled={add.isPending}>
                  <UserPlus />
                  {t("groups.add")}
                </Button>
              </form>
              <p className="text-xs text-muted-foreground">{t("groups.ssoHint")}</p>
              {data.members.length === 0 ? (
                <Empty>{t("groups.noMembers")}</Empty>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("login.username")}</TableHead>
                      <TableHead>{t("admin.source")}</TableHead>
                      <TableHead>{t("admin.status")}</TableHead>
                      <TableHead />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {data.members.map((m) => (
                      <TableRow key={m.id}>
                        <TableCell>
                          <span className="font-medium">{m.username}</span>
                          {m.display_name ? (
                            <span className="ml-2 text-xs text-muted-foreground">{m.display_name}</span>
                          ) : null}
                        </TableCell>
                        <TableCell>
                          <Badge variant="outline">
                            {t(`userSource.${m.source}`, { defaultValue: m.source })}
                          </Badge>
                        </TableCell>
                        <TableCell className="text-xs">{t(`userStatus.${m.status}`)}</TableCell>
                        <TableCell className="text-right">
                          {m.source === "local" ? (
                            <Button
                              variant="ghost"
                              size="sm"
                              aria-label={t("groups.removeMember", { username: m.username })}
                              disabled={setMember.isPending}
                              onClick={() => setMember.mutate({ group: name, id: m.id, member: false })}
                            >
                              <UserMinus />
                              {t("groups.remove")}
                            </Button>
                          ) : null}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
              {data.members_truncated ? (
                <p className="text-xs text-muted-foreground">{t("groups.truncated")}</p>
              ) : null}
            </section>
            <section className="grid gap-2">
              <div className="flex items-center justify-between">
                <h3 className="text-sm font-semibold">{t("admin.grants")}</h3>
                <Link className="text-sm text-primary hover:underline" to="/admin/grants">
                  {t("groups.manageGrants")}
                </Link>
              </div>
              {data.admin ? <p className="text-xs text-muted-foreground">{t("groups.adminHint")}</p> : null}
              {data.grants.length === 0 ? (
                <Empty>{t("admin.noGrants")}</Empty>
              ) : (
                <ul className="grid gap-1 text-sm">
                  {data.grants.map((g) => (
                    <li key={g.id} className="flex flex-wrap items-center gap-2">
                      <Badge variant="secondary">{t(`scopes.${g.action}`)}</Badge>
                      <span>{g.repository || g.repository_format || t("admin.allRepositories")}</span>
                      {g.path_prefix ? <span className="font-mono text-xs">{g.path_prefix}</span> : null}
                    </li>
                  ))}
                </ul>
              )}
            </section>
            <section className="grid gap-2">
              <div className="flex items-center justify-between">
                <h3 className="text-sm font-semibold">{t("nav.namespaces")}</h3>
                <Link className="text-sm text-primary hover:underline" to="/namespaces">
                  {t("groups.manageNamespaces")}
                </Link>
              </div>
              {data.namespaces.length === 0 ? (
                <Empty>{t("groups.noNamespaces")}</Empty>
              ) : (
                <ul className="grid gap-1 text-sm">
                  {data.namespaces.map((n) => (
                    <li key={n.id} className="flex flex-wrap items-center gap-2">
                      <Badge variant="outline">{n.format}</Badge>
                      <span className="font-mono">{n.prefix}</span>
                      <span className="text-xs text-muted-foreground">
                        {t(`namespaceStatus.${n.status}`)}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </section>
          </>
        )}
      </CardContent>
    </Card>
  );
}

export function GroupsSection() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const selected = params.get("group") ?? "";
  const groups = useGroupSummaries();
  const select = (name: string) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (name) next.set("group", name);
        else next.delete("group");
        return next;
      },
      { replace: true },
    );
  return (
    <>
      <Card className="py-2">
        <CardHeader className="px-4 pt-2">
          <CardTitle>{t("groups.title")}</CardTitle>
          <CardDescription>{t("groups.description")}</CardDescription>
        </CardHeader>
        <CardContent className="px-2">
          <ErrorMessage error={groups.error} />
          {groups.isPending ? (
            <Loading />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("groups.name")}</TableHead>
                  <TableHead className="text-right">{t("groups.memberCount")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {(groups.data ?? []).map((g) => (
                  <TableRow key={g.name} data-state={g.name === selected ? "selected" : undefined}>
                    <TableCell>
                      <button
                        type="button"
                        className="font-mono text-primary hover:underline"
                        onClick={() => select(g.name)}
                      >
                        {g.name}
                      </button>
                      {g.admin ? (
                        <Badge className="ml-2" variant="secondary">
                          {t("groups.adminGroup")}
                        </Badge>
                      ) : null}
                    </TableCell>
                    <TableCell className="text-right">{g.members}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      {selected ? <GroupDetail key={selected} name={selected} onClose={() => select("")} /> : null}
    </>
  );
}
