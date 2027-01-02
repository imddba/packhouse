import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";

import { api, unwrap, type Schemas } from "@/api/client";

export type RecycleBinEntry = Schemas["RecycleBinEntry"];

export type RecycleBinFilters = {
  repository?: string;
  package?: string;
  component?: number;
};

export type RecycleBinGroup = {
  key: string;
  repository: string;
  componentId?: number;
  package?: string;
  version?: string;
  entries: RecycleBinEntry[];
  size: number;
  deletedBy: string;
  deletedAt: string;
  expiresAt: string;
  canPurge: boolean;
};

export type VersionTarget = { id: number; version: string };

function groupKey(e: RecycleBinEntry): string {
  return e.version && e.component_id
    ? `${e.repository}|${e.component_id}|${e.version}`
    : `${e.repository}|#${e.id}`;
}

export function groupRecycleBin(entries: RecycleBinEntry[]): RecycleBinGroup[] {
  const groups = new Map<string, RecycleBinGroup>();
  for (const e of entries) {
    const key = groupKey(e);
    const g = groups.get(key);
    if (g) {
      g.entries.push(e);
      g.size += e.size;
      if (e.deleted_at > g.deletedAt) g.deletedAt = e.deleted_at;
      if (e.expires_at < g.expiresAt) g.expiresAt = e.expires_at;
      g.canPurge = g.canPurge && e.can_purge;
      continue;
    }
    groups.set(key, {
      key,
      repository: e.repository,
      componentId: e.component_id,
      package: e.package,
      version: e.version,
      entries: [e],
      size: e.size,
      deletedBy: e.deleted_by,
      deletedAt: e.deleted_at,
      expiresAt: e.expires_at,
      canPurge: e.can_purge,
    });
  }
  return [...groups.values()];
}

export function useRecycleBin(filters: RecycleBinFilters, enabled = true) {
  return useInfiniteQuery({
    queryKey: ["recycle-bin", filters.repository ?? "", filters.package ?? "", filters.component ?? 0],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET("/recycle-bin", {
          params: {
            query: {
              repository: filters.repository || undefined,
              package: filters.package?.trim() || undefined,
              component: filters.component,
              cursor: pageParam,
              limit: 100,
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.next_cursor || undefined,
    enabled,
  });
}

function useInvalidateLifecycle() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ["component"] });
    void qc.invalidateQueries({ queryKey: ["components"] });
    void qc.invalidateQueries({ queryKey: ["recycle-bin"] });
    void qc.invalidateQueries({ queryKey: ["browse"] });
  };
}

export function useDeleteVersion() {
  const invalidate = useInvalidateLifecycle();
  return useMutation({
    mutationFn: ({ id, version }: VersionTarget) =>
      unwrap(api.DELETE("/components/{id}/versions/{version}", { params: { path: { id, version } } })),
    onSuccess: invalidate,
  });
}

export function useRestoreVersion() {
  const invalidate = useInvalidateLifecycle();
  return useMutation({
    mutationFn: ({ id, version }: VersionTarget) =>
      unwrap(api.POST("/components/{id}/versions/{version}/restore", { params: { path: { id, version } } })),
    onSuccess: invalidate,
  });
}

export function useRestoreFiles() {
  const invalidate = useInvalidateLifecycle();
  return useMutation({
    mutationFn: (entries: Pick<RecycleBinEntry, "repository" | "id">[]) =>
      Promise.all(
        entries.map((e) =>
          unwrap(
            api.POST("/repositories/{name}/assets/{id}/restore", {
              params: { path: { name: e.repository, id: e.id } },
            }),
          ),
        ),
      ),
    onSuccess: invalidate,
  });
}

export function useSetDeprecation() {
  const invalidate = useInvalidateLifecycle();
  return useMutation({
    mutationFn: ({ id, version, message }: VersionTarget & { message: string }) =>
      message
        ? unwrap(
            api.PUT("/components/{id}/versions/{version}/deprecation", {
              params: { path: { id, version } },
              body: { message },
            }),
          )
        : unwrap(
            api.DELETE("/components/{id}/versions/{version}/deprecation", {
              params: { path: { id, version } },
            }),
          ),
    onSuccess: invalidate,
  });
}
