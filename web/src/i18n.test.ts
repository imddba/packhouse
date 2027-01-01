import { getI18n } from "react-i18next";

import { formats } from "@/formats";
import en from "@/locales/en.json";
import zh from "@/locales/zh-CN.json";

import { formatLocales, LANGUAGES } from "./i18n";

function keys(o: object, prefix = ""): string[] {
  return Object.entries(o).flatMap(([k, v]) =>
    v && typeof v === "object" ? keys(v as object, `${prefix}${k}.`) : [`${prefix}${k}`],
  );
}

describe("locales", () => {
  it("keeps both shared locales in sync", () => {
    expect(keys(zh).sort()).toEqual(keys(en).sort());
  });

  it("has a locale bundle in every language for every registered format", () => {
    const locales = formatLocales();
    expect(Object.keys(locales).sort()).toEqual(Object.keys(formats).sort());
    for (const [format, bundle] of Object.entries(locales)) {
      const english = keys(bundle.en ?? {}).sort();
      expect({ format, languages: Object.keys(bundle).sort() }).toEqual({
        format,
        languages: [...LANGUAGES].sort(),
      });
      expect({ format, keys: keys(bundle["zh-CN"] ?? {}).sort() }).toEqual({ format, keys: english });
      expect(english.length).toBeGreaterThan(0);
    }
  });

  it("loads format namespaces with a fallback to the shared strings", () => {
    const i18n = getI18n();
    const t = i18n.getFixedT("en", "go");
    expect(t("upload.moduleZip")).toBe("Module zip");
    expect(t("upload.submit")).toBe("Upload");
    expect(i18n.t("maven:versionPolicy.snapshot", { lng: "zh-CN" })).toBe("快照");
  });
});
