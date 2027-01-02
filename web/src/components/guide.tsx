import { BookOpen } from "lucide-react";
import type { ReactNode } from "react";
import { Trans, useTranslation } from "react-i18next";
import { Link } from "react-router";

import { buttonVariants } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";

export function guidePath(format: string, section?: string): string {
  const path = `/guide/${encodeURIComponent(format)}`;
  return section ? `${path}#${section}` : path;
}

export function GuideLink({
  format,
  section,
  className,
}: {
  format: string;
  section?: string;
  className?: string;
}) {
  const { t } = useTranslation();
  return (
    <Link
      className={cn(buttonVariants({ variant: "outline", size: "sm" }), className)}
      to={guidePath(format, section)}
    >
      <BookOpen />
      {t("guide.link")}
    </Link>
  );
}

const inline = "rounded bg-muted px-1 py-0.5 font-mono text-[0.8em]";
const link = "text-primary hover:underline";

function components() {
  return {
    code: <code className={inline} />,
    strong: <strong className="font-semibold" />,
    tokens: <Link className={link} to="/tokens" />,
    namespaces: <Link className={link} to="/namespaces" />,
    upload: <Link className={link} to="/upload" />,
    search: <Link className={link} to="/search" />,
    repositories: <Link className={link} to="/repositories" />,
    recycle: <Link className={link} to="/recycle-bin" />,
  };
}

export function GuideText({
  k,
  values,
  as: Tag = "p",
  className,
}: {
  k: string;
  values?: Record<string, string>;
  as?: "p" | "span" | "div";
  className?: string;
}) {
  const { t } = useTranslation();
  return (
    <Tag className={cn(Tag === "p" && "text-sm leading-relaxed", className)}>
      <Trans t={t} i18nKey={k} values={values} components={components()} />
    </Tag>
  );
}

function entries(t: (key: string, options: { returnObjects: true }) => unknown, k: string): string[] {
  const value = t(k, { returnObjects: true });
  return value && typeof value === "object" ? Object.keys(value) : [];
}

export function GuideList({ k, values }: { k: string; values?: Record<string, string> }) {
  const { t } = useTranslation();
  return (
    <ul className="ml-5 grid list-disc gap-1.5 text-sm leading-relaxed">
      {entries(t, k).map((item) => (
        <li key={item}>
          <GuideText as="span" k={`${k}.${item}`} values={values} />
        </li>
      ))}
    </ul>
  );
}

const errorColumns: [string, string] = ["guide.errorColumn", "guide.meaningColumn"];

export function GuideTerms({ k, columns = errorColumns }: { k: string; columns?: [string, string] }) {
  const { t } = useTranslation();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className="w-48">{t(columns[0])}</TableHead>
          <TableHead>{t(columns[1])}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {entries(t, k).map((item) => (
          <TableRow key={item}>
            <TableCell className="align-top font-mono text-xs">{t(`${k}.${item}.code`)}</TableCell>
            <TableCell className="text-sm whitespace-normal">
              <GuideText as="span" k={`${k}.${item}.text`} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

export function ClientVersions({ rows }: { rows: { client: string; minimum: string }[] }) {
  const { t } = useTranslation();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("guide.clientColumn")}</TableHead>
          <TableHead>{t("guide.minimumColumn")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((r) => (
          <TableRow key={r.client}>
            <TableCell>{r.client}</TableCell>
            <TableCell className="font-mono text-xs">{r.minimum}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

export function Callout({ children, tone = "info" }: { children: ReactNode; tone?: "info" | "warning" }) {
  return (
    <div
      role="note"
      className={cn(
        "rounded-md border-l-4 px-4 py-3 text-sm",
        tone === "warning" ? "border-amber-500 bg-amber-50 text-amber-950" : "border-primary bg-accent/60",
      )}
    >
      {children}
    </div>
  );
}

export function GuideSectionView({
  id,
  title,
  children,
}: {
  id: string;
  title: ReactNode;
  children: ReactNode;
}) {
  return (
    <section id={id} aria-labelledby={`${id}-title`} className="grid scroll-mt-20 gap-3">
      <h2 id={`${id}-title`} className="text-lg font-semibold tracking-tight">
        <Link to={`#${id}`} className="hover:underline">
          {title}
        </Link>
      </h2>
      {children}
    </section>
  );
}
