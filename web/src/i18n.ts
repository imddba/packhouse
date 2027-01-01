import { createInstance } from "i18next";
import { initReactI18next } from "react-i18next";

import en from "./locales/en.json";
import zhCN from "./locales/zh-CN.json";

export const LANGUAGES = ["zh-CN", "en"] as const;
export type Language = (typeof LANGUAGES)[number];
const STORAGE_KEY = "packhouse.language";
const SHARED_NS = "translation";

type Messages = Record<string, unknown>;

const formatLocaleFiles = import.meta.glob<Messages>("./formats/*/locales/*.json", {
  eager: true,
  import: "default",
});

export function formatLocales(): Record<string, Record<string, Messages>> {
  const out: Record<string, Record<string, Messages>> = {};
  for (const [path, messages] of Object.entries(formatLocaleFiles)) {
    const [, format = "", lang = ""] = /\/formats\/([^/]+)\/locales\/([^/]+)\.json$/.exec(path) ?? [];
    (out[format] ??= {})[lang] = messages;
  }
  return out;
}

function resources() {
  const shared: Record<Language, Messages> = { en, "zh-CN": zhCN };
  const locales = formatLocales();
  return Object.fromEntries(
    LANGUAGES.map((lang) => [
      lang,
      {
        [SHARED_NS]: shared[lang],
        ...Object.fromEntries(Object.entries(locales).map(([format, m]) => [format, m[lang] ?? {}])),
      },
    ]),
  );
}

const resourceBundle = resources();
const i18n = createInstance();

function initialLanguage(): Language {
  const stored = globalThis.localStorage?.getItem(STORAGE_KEY);
  if (stored === "en" || stored === "zh-CN") return stored;
  return globalThis.navigator?.language?.toLowerCase().startsWith("zh") === false ? "en" : "zh-CN";
}

export function setLanguage(lang: Language) {
  globalThis.localStorage?.setItem(STORAGE_KEY, lang);
  void i18n.changeLanguage(lang);
  document.documentElement.lang = lang;
}

void i18n.use(initReactI18next).init({
  resources: resourceBundle,
  ns: Object.keys(resourceBundle.en ?? {}),
  defaultNS: SHARED_NS,
  fallbackNS: SHARED_NS,
  lng: initialLanguage(),
  fallbackLng: "en",
  interpolation: { escapeValue: false },
});
