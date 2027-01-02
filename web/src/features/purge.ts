import { useMutation, useQueryClient } from "@tanstack/react-query";

import { CLIENT_HEADER, toApiError } from "@/api/client";

export const PURGE_URL = "/api/internal/purge";

export type PurgeRequest = {
  repository: string;
  target: "file" | "version";
  path?: string;
  package?: string;
  version?: string;
  reason: string;
  deny?: boolean;
};

export type PurgeResult = {
  repository: string;
  files: { path: string; sha256?: string; size?: number }[];
  package?: string;
  version?: string;
  version_purged: boolean;
  denied: boolean;
};

export async function purge(body: PurgeRequest): Promise<PurgeResult> {
  const response = await globalThis.fetch(`${globalThis.location?.origin ?? ""}${PURGE_URL}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", [CLIENT_HEADER]: "portal" },
    body: JSON.stringify(body),
  });
  const data: unknown = await response.json().catch(() => undefined);
  if (!response.ok) throw toApiError(response.status, data);
  return data as PurgeResult;
}

export function usePurge() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: purge,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["component"] });
      void qc.invalidateQueries({ queryKey: ["browse"] });
      void qc.invalidateQueries({ queryKey: ["repositories"] });
      void qc.invalidateQueries({ queryKey: ["recycle-bin"] });
    },
  });
}
