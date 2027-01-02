import { getI18n } from "react-i18next";

import { intervalText, scheduleText, weekdayName } from "./job-timing";

const en = () => getI18n().getFixedT("en");
const zh = () => getI18n().getFixedT("zh-CN");

describe("job timing", () => {
  it("renders intervals in both languages", () => {
    expect(intervalText(en(), 3600)).toBe("1 hour");
    expect(intervalText(en(), 90)).toBe("1 minute 30 seconds");
    expect(intervalText(zh(), 2 * 86400 + 3600)).toBe("2 天 1 小时");
    expect(intervalText(en(), 0)).toBe("0 seconds");
  });

  it("names weekdays with Sunday as zero", () => {
    expect(weekdayName(0, "en")).toBe("Sunday");
    expect(weekdayName(6, "en")).toBe("Saturday");
  });

  it("builds the schedule from structured fields and falls back to the server text", () => {
    const daily = {
      schedule: "daily at 03:00 Local",
      timing: { kind: "daily", at: "03:00", time_zone: "Local" },
    };
    expect(scheduleText(zh(), daily, "zh-CN")).toBe("每天 03:00（服务器时区）");
    expect(scheduleText(en(), daily, "en")).toBe("Daily at 03:00 (server time zone)");
    expect(
      scheduleText(en(), { schedule: "every 1h0m0s", timing: { kind: "every", every_seconds: 3600 } }, "en"),
    ).toBe("Every 1 hour");
    expect(scheduleText(zh(), { schedule: "on demand", timing: { kind: "on_demand" } }, "zh-CN")).toBe(
      "按需",
    );
    expect(scheduleText(en(), { schedule: "hourly", timing: { kind: "cron" } }, "en")).toBe("hourly");
    expect(scheduleText(en(), { schedule: "old server" }, "en")).toBe("old server");
  });
});
