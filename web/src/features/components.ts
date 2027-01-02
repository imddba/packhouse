import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, unwrap, type Schemas } from "@/api/client";

export type ComponentSort = Schemas["ComponentSort"];

export type SearchFilters = {
  q: string;
  repository: string;
  format: string;
  sort: string;
};

const CHECKSUM = /^(?:[0-9a-f]{32}|[0-9a-f]{40}|[0-9a-f]{64}|[0-9a-f]{128})$/i;

export function isChecksum(q: string): boolean {
  return CHECKSUM.test(q.trim());
}

function sortOf(value: string): ComponentSort | undefined {
  return value === "downloads" ? "downloads" : undefined;
}

export function useSearch({ q, repository, format, sort }: SearchFilters) {
  const trimmed = q.trim();
  return useInfiniteQuery({
    queryKey: ["components", trimmed, repository, format, sort],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET("/components", {
          params: {
            query: {
              ...(isChecksum(trimmed) ? { checksum: trimmed } : { q: trimmed || undefined }),
              repository: repository || undefined,
              format: format || undefined,
              sort: sortOf(sort),
              cursor: pageParam,
              limit: 50,
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
}

export function useRecentComponents(limit: number) {
  return useQuery({
    queryKey: ["components", "recent", limit],
    queryFn: async () => (await unwrap(api.GET("/components", { params: { query: { limit } } }))).items,
  });
}

export function useComponent(id: number) {
  return useQuery({
    queryKey: ["component", id],
    queryFn: () => unwrap(api.GET("/components/{id}", { params: { path: { id } } })),
    enabled: Number.isFinite(id),
  });
}

export function useComponentVersions(id: number) {
  return useInfiniteQuery({
    queryKey: ["component", id, "versions"],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET("/components/{id}/versions", {
          params: { path: { id }, query: { cursor: pageParam, limit: 20 } },
        }),
      ),
    getNextPageParam: (last) => last.next_cursor || undefined,
    enabled: Number.isFinite(id),
  });
}

export function useComponentVersion(id: number, version: string) {
  return useQuery({
    queryKey: ["component", id, "version", version],
    queryFn: () =>
      unwrap(api.GET("/components/{id}/versions/{version}", { params: { path: { id, version } } })),
    enabled: Number.isFinite(id) && version !== "",
  });
}

export function useDeleteAsset() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ repository, id }: { repository: string; id: number }) =>
      unwrap(api.DELETE("/repositories/{name}/assets/{id}", { params: { path: { name: repository, id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["component"] }),
  });
}

export function externalUrl(value: string | undefined): string | undefined {
  if (!value) return undefined;
  try {
    const u = new URL(value);
    return u.protocol === "https:" || u.protocol === "http:" ? u.toString() : undefined;
  } catch {
    return undefined;
  }
}
