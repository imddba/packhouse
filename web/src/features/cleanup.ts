import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";

import { api, unwrap, type Schemas } from "@/api/client";

export type CleanupPolicy = Schemas["CleanupPolicy"];
export type CleanupRules = Schemas["CleanupRules"];
export type CleanupPreviewRun = Schemas["CleanupPreviewRun"];
export type CleanupPolicyInput = Schemas["CleanupPolicyInput"];

const key = (repo: string) => ["cleanup-policies", repo];

export function useCleanupPolicies(repo: string) {
  return useQuery({
    queryKey: key(repo),
    queryFn: () =>
      unwrap(api.GET("/repositories/{name}/cleanup-policies", { params: { path: { name: repo } } })),
  });
}

export function useSaveCleanupPolicy(repo: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: CleanupPolicyInput }) =>
      id === undefined
        ? unwrap(
            api.POST("/repositories/{name}/cleanup-policies", { params: { path: { name: repo } }, body }),
          )
        : unwrap(api.PUT("/cleanup-policies/{id}", { params: { path: { id } }, body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: key(repo) }),
  });
}

export function useDeleteCleanupPolicy(repo: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => unwrap(api.DELETE("/cleanup-policies/{id}", { params: { path: { id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: key(repo) }),
  });
}

export const PREVIEW_POLL_MS = 1500;

const previewKey = (id: number) => ["cleanup-preview", id];

export function useCleanupPreview(repo: string, id: number | null) {
  const qc = useQueryClient();
  const query = useQuery({
    queryKey: previewKey(id ?? 0),
    queryFn: () =>
      unwrap(api.GET("/cleanup-policies/{id}/preview-run", { params: { path: { id: id ?? 0 } } })),
    enabled: id !== null,
    refetchInterval: (q) => {
      const status = q.state.data?.status;
      return status === "queued" || status === "running" ? PREVIEW_POLL_MS : false;
    },
  });
  const status = query.data?.status;
  useEffect(() => {
    if (status === "succeeded") void qc.invalidateQueries({ queryKey: key(repo) });
  }, [qc, repo, status]);
  return query;
}

export function useStartCleanupPreview() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) =>
      unwrap(api.POST("/cleanup-policies/{id}/preview-run", { params: { path: { id } } })),
    onSuccess: (run, id) => qc.setQueryData(previewKey(id), run),
  });
}

export function useSetCleanupPolicyEnabled(repo: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, enabled }: { id: number; enabled: boolean }) =>
      enabled
        ? unwrap(api.POST("/cleanup-policies/{id}/enable", { params: { path: { id } } }))
        : unwrap(api.POST("/cleanup-policies/{id}/disable", { params: { path: { id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: key(repo) }),
  });
}
