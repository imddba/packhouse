import type { ComponentType, ReactNode } from "react";
import type { UseFormRegisterReturn } from "react-hook-form";

import type { Repository, Schemas } from "@/api/client";

export type FormatSettings = Schemas["FormatSettings"];

export type RepositoryType = Schemas["RepositoryType"];

export type SettingsValues = Record<string, string>;

export type SetupPanelProps = { repo: Repository; canPublish: boolean };

export type UploadPrefill = Record<string, string>;

export type UploadFormProps = {
  repository: string;
  picker: ReactNode;
  files?: File[];
  prefill?: UploadPrefill;
};

export type UploadDetection = {
  matches: (file: File) => Promise<boolean>;
  prefill?: (files: File[]) => Promise<UploadPrefill>;
};

export type RepositoryFieldsProps = {
  type: RepositoryType;
  field: (name: string) => UseFormRegisterReturn;
};

export type SettingsEditor = {
  toValues: (settings: FormatSettings | undefined) => SettingsValues;
  toSettings: (values: SettingsValues, type: RepositoryType) => FormatSettings | undefined;
  Fields: ComponentType<RepositoryFieldsProps>;
};

export type NamespaceRules = {
  placeholder: string;
  hintKey: string;
  pathPrefix: (prefix: string) => string;
};

export type UsageSnippet = {
  id: string;
  labelKey: string;
  code: string;
};

export type GuideProps = {
  install: Repository;
  publish: Repository;
  repositories: Repository[];
};

export type GuideSection = {
  id: string;
  titleKey: string;
  Body: ComponentType<GuideProps>;
};

export type FormatGuide = {
  summaryKey: string;
  credentials: { section: string; labelKey: string };
  defaults: { install: string; publish: string };
  sections: GuideSection[];
};

export type FormatDescriptor = {
  name: string;
  label: string;
  upstreamPlaceholder: string;
  allowedNamesHintKey: string;
  SetupPanel: ComponentType<SetupPanelProps>;
  UploadForm?: ComponentType<UploadFormProps>;
  uploadDetection?: UploadDetection;
  acceptsUpload?: (hosted: Repository) => boolean;
  policyKey?: (repo: Repository) => string | undefined;
  usageSnippets?: (name: string, version: string) => UsageSnippet[];
  namespace?: NamespaceRules;
  settings?: SettingsEditor;
  sameNameShield?: boolean;
  guide?: FormatGuide;
};
