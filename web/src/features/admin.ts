import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, unwrap, type GrantInput, type Schemas } from "@/api/client";
import { systemInfoKey } from "@/features/session";

export function useUsers(q: string) {
  return useInfiniteQuery({
    queryKey: ["users", q],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(api.GET("/users", { params: { query: { q: q || undefined, cursor: pageParam, limit: 100 } } })),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
}

export function useCreateUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: Schemas["UserInput"]) => unwrap(api.POST("/users", { body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["users"] }),
  });
}

export function useUpdateUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: Schemas["UserUpdate"] }) =>
      unwrap(api.PATCH("/users/{id}", { params: { path: { id } }, body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["users"] }),
  });
}

export function useResetPassword() {
  return useMutation({
    mutationFn: ({ id, password }: { id: number; password: string }) =>
      unwrap(api.PUT("/users/{id}/password", { params: { path: { id } }, body: { password } })),
  });
}

export function useGroups(enabled = true) {
  return useQuery({
    queryKey: ["groups"],
    queryFn: async () => (await unwrap(api.GET("/groups"))).items,
    enabled,
  });
}

export function useGrants() {
  return useQuery({ queryKey: ["grants"], queryFn: async () => (await unwrap(api.GET("/grants"))).items });
}

export function useCreateGrant() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: GrantInput) => unwrap(api.POST("/grants", { body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["grants"] }),
  });
}

export function useDeleteGrant() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => unwrap(api.DELETE("/grants/{id}", { params: { path: { id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["grants"] }),
  });
}

export function useAudit() {
  return useInfiniteQuery({
    queryKey: ["audit"],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(api.GET("/audit", { params: { query: { cursor: pageParam, limit: 100 } } })),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
}

export function splitList(value: string): string[] {
  return value
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export const authSettingsKey = ["auth-settings"] as const;

export function useAuthSettings() {
  return useQuery({ queryKey: authSettingsKey, queryFn: () => unwrap(api.GET("/settings/auth")) });
}

export function useUpdateAuthSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: Schemas["LoginMethods"]) => unwrap(api.PUT("/settings/auth", { body })),
    onSuccess: (data) => {
      qc.setQueryData(authSettingsKey, data);
      return qc.invalidateQueries({ queryKey: systemInfoKey });
    },
  });
}
