import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, unwrap, type Schemas } from "@/api/client";

export type CleanupPolicy = Schemas["CleanupPolicy"];
export type CleanupRules = Schemas["CleanupRules"];
export type CleanupPreview = Schemas["CleanupPreview"];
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

export function usePreviewCleanupPolicy(repo: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) =>
      unwrap(api.POST("/cleanup-policies/{id}/preview", { params: { path: { id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: key(repo) }),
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
