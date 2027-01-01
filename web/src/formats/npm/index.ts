import type { FormatDescriptor } from "@/formats/types";

import { NpmRepositoryFields, toSettings, toValues } from "./settings";
import { NpmSetup } from "./setup";
import { installSnippet } from "./snippets";
import { NpmUploadForm } from "./upload-form";

export const npm: FormatDescriptor = {
  name: "npm",
  label: "npm",
  upstreamPlaceholder: "https://registry.npmjs.org",
  allowedNamesHintKey: "npm:allowedNamesHint",
  SetupPanel: NpmSetup,
  UploadForm: NpmUploadForm,
  usageSnippet: installSnippet,
  namespace: { placeholder: "@company", hintKey: "npm:namespace.prefixHint" },
  settings: { toValues, toSettings, Fields: NpmRepositoryFields },
  sameNameShield: true,
};
