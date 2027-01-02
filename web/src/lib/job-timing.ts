import type { TFunction } from "i18next";

import type { Schemas } from "@/api/client";

type Job = Pick<Schemas["Job"], "schedule" | "timing">;

const UNITS = [
  ["day", 86400],
  ["hour", 3600],
  ["minute", 60],
  ["second", 1],
] as const;

export function intervalText(t: TFunction, seconds: number): string {
  let rest = Math.max(0, Math.round(seconds));
  const parts: string[] = [];
  for (const [unit, size] of UNITS) {
    const count = Math.floor(rest / size);
    rest -= count * size;
    if (count > 0) parts.push(t(`jobs.timing.units.${unit}`, { count }));
  }
  return parts.length ? parts.join(t("jobs.timing.separator")) : t("jobs.timing.units.second", { count: 0 });
}

export function weekdayName(day: number, language: string): string {
  return new Intl.DateTimeFormat(language, { weekday: "long", timeZone: "UTC" }).format(
    new Date(Date.UTC(2023, 0, 1 + day)),
  );
}

export function scheduleText(t: TFunction, job: Job, language: string): string {
  const timing = job.timing;
  if (!timing) return job.schedule;
  const zone = timing.time_zone === "Local" ? t("jobs.timing.serverZone") : (timing.time_zone ?? "UTC");
  switch (timing.kind) {
    case "every":
      return timing.every_seconds
        ? t("jobs.timing.every", { interval: intervalText(t, timing.every_seconds) })
        : job.schedule;
    case "daily":
      return t("jobs.timing.daily", { at: timing.at, zone });
    case "weekly":
      return t("jobs.timing.weekly", {
        day: weekdayName(timing.weekday ?? 0, language),
        at: timing.at,
        zone,
      });
    case "on_demand":
      return t("jobs.onDemand");
  }
  return job.schedule;
}
