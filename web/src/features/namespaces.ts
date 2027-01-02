import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, unwrap, type Schemas } from "@/api/client";

export type NamespaceStatus = Schemas["NamespaceStatus"];

const namespacesKey = ["namespaces"] as const;

export function useNamespaces(status?: NamespaceStatus, enabled = true) {
  return useQuery({
    queryKey: [...namespacesKey, status ?? "all"],
    queryFn: async () => (await unwrap(api.GET("/namespaces", { params: { query: { status } } }))).items,
    enabled,
  });
}

function useNamespaceMutation<T, R>(fn: (arg: T) => Promise<R>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => qc.invalidateQueries({ queryKey: namespacesKey }),
  });
}

export function useRequestNamespace() {
  return useNamespaceMutation((body: Schemas["NamespaceInput"]) => unwrap(api.POST("/namespaces", { body })));
}

export function useApproveNamespace() {
  return useNamespaceMutation((id: number) =>
    unwrap(api.POST("/namespaces/{id}/approve", { params: { path: { id } } })),
  );
}

export function useRejectNamespace() {
  return useNamespaceMutation((id: number) =>
    unwrap(api.POST("/namespaces/{id}/reject", { params: { path: { id } } })),
  );
}

export function useDeleteNamespace() {
  return useNamespaceMutation((id: number) =>
    unwrap(api.DELETE("/namespaces/{id}", { params: { path: { id } } })),
  );
}
