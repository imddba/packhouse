import type { FormatDescriptor } from "@/formats/types";

import { mavenGuide } from "./guide";
import { MavenRepositoryFields, policyKey, toSettings, toValues, versionPolicy } from "./settings";
import { MavenSetup } from "./setup";
import { usageSnippets } from "./snippets";
import { mavenDetection } from "./upload";
import { MavenUploadForm } from "./upload-form";

export const maven: FormatDescriptor = {
  name: "maven",
  label: "Maven",
  upstreamPlaceholder: "https://repo1.maven.org/maven2/",
  allowedNamesHintKey: "maven:allowedNamesHint",
  SetupPanel: MavenSetup,
  UploadForm: MavenUploadForm,
  uploadDetection: mavenDetection,
  acceptsUpload: (hosted) => versionPolicy(hosted) !== "snapshot",
  policyKey,
  usageSnippets,
  namespace: {
    placeholder: "com.company.team",
    hintKey: "maven:namespace.prefixHint",
    pathPrefix: (prefix) =>
      `${prefix
        .trim()
        .replace(/^\.+|\.+$/g, "")
        .replaceAll(".", "/")}/`,
  },
  settings: { toValues, toSettings, Fields: MavenRepositoryFields },
  guide: mavenGuide,
};
