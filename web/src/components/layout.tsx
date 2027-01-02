import { BookOpen, Boxes, FolderTree, KeyRound, LogIn, LogOut, Search, Shield, Upload } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, Outlet, useLocation, useNavigate } from "react-router";

import { PasswordGate } from "@/components/guards";
import { Button } from "@/components/ui/button";
import { useLogout, useSession, useSystemInfo } from "@/features/session";
import { LANGUAGES, setLanguage, type Language } from "@/i18n";
import { cn } from "@/lib/utils";

function NavItem({ to, icon, children }: { to: string; icon: React.ReactNode; children: React.ReactNode }) {
  return (
    <NavLink
      to={to}
      className={({ isActive }) =>
        cn(
          "flex items-center gap-2 rounded-md px-3 py-1.5 text-sm font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground [&_svg]:size-4",
          isActive && "bg-accent text-accent-foreground",
        )
      }
    >
      {icon}
      {children}
    </NavLink>
  );
}

export function Layout() {
  const { t, i18n } = useTranslation();
  const { data: session } = useSession();
  const { data: info } = useSystemInfo();
  const logout = useLogout();
  const navigate = useNavigate();
  const location = useLocation();

  return (
    <div className="min-h-screen">
      <header className="sticky top-0 z-10 border-b bg-card/90 backdrop-blur">
        <div className="mx-auto flex h-14 max-w-7xl items-center gap-4 px-4">
          <Link to="/" className="flex items-center gap-2 font-semibold">
            <Boxes className="size-5 text-primary" />
            Packhouse
          </Link>
          <nav className="flex flex-1 items-center gap-1 overflow-x-auto">
            <NavItem to="/repositories" icon={<Boxes />}>
              {t("nav.repositories")}
            </NavItem>
            <NavItem to="/search" icon={<Search />}>
              {t("nav.search")}
            </NavItem>
            <NavItem to="/guide" icon={<BookOpen />}>
              {t("nav.guide")}
            </NavItem>
            {session ? (
              <>
                <NavItem to="/upload" icon={<Upload />}>
                  {t("nav.upload")}
                </NavItem>
                <NavItem to="/tokens" icon={<KeyRound />}>
                  {t("nav.tokens")}
                </NavItem>
                <NavItem to="/namespaces" icon={<FolderTree />}>
                  {t("nav.namespaces")}
                </NavItem>
              </>
            ) : null}
            {session?.admin ? (
              <NavItem to="/admin" icon={<Shield />}>
                {t("nav.admin")}
              </NavItem>
            ) : null}
          </nav>
          <select
            aria-label={t("nav.language")}
            className="h-8 rounded-md border bg-card px-2 text-sm"
            value={i18n.language}
            onChange={(e) => setLanguage(e.target.value as Language)}
          >
            {LANGUAGES.map((l) => (
              <option key={l} value={l}>
                {t(`languages.${l}`)}
              </option>
            ))}
          </select>
          {session ? (
            <div className="flex items-center gap-1">
              {session.source === "local" ? (
                <Link to="/password" className="px-2 text-sm text-muted-foreground hover:text-foreground">
                  {session.display_name || session.username}
                </Link>
              ) : (
                <span className="px-2 text-sm text-muted-foreground">
                  {session.display_name || session.username}
                </span>
              )}
              <Button
                variant="ghost"
                size="icon"
                aria-label={t("nav.logout")}
                onClick={() => logout.mutate(undefined, { onSettled: () => navigate("/login") })}
              >
                <LogOut />
              </Button>
            </div>
          ) : location.pathname === "/login" ? null : (
            <Button variant="outline" size="sm" onClick={() => navigate("/login")}>
              <LogIn />
              {t("nav.login")}
            </Button>
          )}
        </div>
      </header>
      <main className="mx-auto max-w-7xl px-4 py-8">
        <PasswordGate>
          <Outlet />
        </PasswordGate>
      </main>
      <footer className="mx-auto max-w-7xl px-4 pb-6 text-xs text-muted-foreground">
        Packhouse {info?.version}
      </footer>
    </div>
  );
}

export function AdminLayout() {
  const { t } = useTranslation();
  const tabs = [
    ["/admin", t("overview.tab")],
    ["/admin/repositories", t("admin.repositories")],
    ["/admin/users", t("admin.users")],
    ["/admin/grants", t("admin.grants")],
    ["/admin/webhooks", t("webhooks.title")],
    ["/admin/migrations", t("migrations.tab")],
    ["/admin/audit", t("admin.audit")],
    ["/admin/jobs", t("jobs.tab")],
    ["/admin/recycle-bin", t("recycleBin.title")],
  ] as const;
  return (
    <div>
      <nav className="mb-6 flex gap-1 border-b">
        {tabs.map(([to, label]) => (
          <NavLink
            key={to}
            to={to}
            end={to === "/admin"}
            className={({ isActive }) =>
              cn(
                "-mb-px border-b-2 border-transparent px-3 py-2 text-sm font-medium text-muted-foreground hover:text-foreground",
                isActive && "border-primary text-foreground",
              )
            }
          >
            {label}
          </NavLink>
        ))}
      </nav>
      <Outlet />
    </div>
  );
}
