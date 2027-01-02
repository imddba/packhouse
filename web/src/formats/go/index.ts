import type { FormatDescriptor } from "@/formats/types";

import { goGuide } from "./guide";
import { usageSnippets } from "./module";
import { GoRepositoryFields, toSettings, toValues } from "./settings";
import { GoSetup } from "./setup";
import { goDetection } from "./upload";
import { GoUploadForm } from "./upload-form";

export const go: FormatDescriptor = {
  name: "go",
  label: "Go",
  upstreamPlaceholder: "https://proxy.golang.org",
  allowedNamesHintKey: "go:allowedNamesHint",
  SetupPanel: GoSetup,
  UploadForm: GoUploadForm,
  uploadDetection: goDetection,
  usageSnippets,
  namespace: {
    placeholder: "git.example.com/team/",
    hintKey: "go:namespace.prefixHint",
    pathPrefix: (prefix) => prefix.trim(),
  },
  settings: { toValues, toSettings, Fields: GoRepositoryFields },
  guide: goGuide,
};
