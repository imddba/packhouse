import type { FormatDescriptor } from "@/formats/types";

import { npmGuide } from "./guide";
import { NpmRepositoryFields, toSettings, toValues } from "./settings";
import { NpmSetup } from "./setup";
import { usageSnippets } from "./snippets";
import { npmDetection } from "./upload";
import { NpmUploadForm } from "./upload-form";

export const npm: FormatDescriptor = {
  name: "npm",
  label: "npm",
  upstreamPlaceholder: "https://registry.npmjs.org",
  allowedNamesHintKey: "npm:allowedNamesHint",
  SetupPanel: NpmSetup,
  UploadForm: NpmUploadForm,
  uploadDetection: npmDetection,
  usageSnippets,
  namespace: {
    placeholder: "@company",
    hintKey: "npm:namespace.prefixHint",
    pathPrefix: (prefix) => `${prefix.trim().replace(/\/+$/, "").toLowerCase()}/`,
  },
  settings: { toValues, toSettings, Fields: NpmRepositoryFields },
  sameNameShield: true,
  guide: npmGuide,
};
