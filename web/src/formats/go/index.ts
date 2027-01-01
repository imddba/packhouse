import type { FormatDescriptor } from "@/formats/types";

import { goGetSnippet } from "./module";
import { GoRepositoryFields, toSettings, toValues } from "./settings";
import { GoSetup } from "./setup";
import { GoUploadForm } from "./upload-form";

export const go: FormatDescriptor = {
  name: "go",
  label: "Go",
  upstreamPlaceholder: "https://proxy.golang.org",
  allowedNamesHintKey: "go:allowedNamesHint",
  SetupPanel: GoSetup,
  UploadForm: GoUploadForm,
  usageSnippet: goGetSnippet,
  namespace: { placeholder: "git.example.com/team/", hintKey: "go:namespace.prefixHint" },
  settings: { toValues, toSettings, Fields: GoRepositoryFields },
};
