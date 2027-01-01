import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, unwrap } from "@/api/client";

const CHECKSUM = /^(?:[0-9a-f]{32}|[0-9a-f]{40}|[0-9a-f]{64}|[0-9a-f]{128})$/i;

export function isChecksum(q: string): boolean {
  return CHECKSUM.test(q.trim());
}

export function useSearch(q: string, repository: string) {
  const trimmed = q.trim();
  return useInfiniteQuery({
    queryKey: ["components", trimmed, repository],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET("/components", {
          params: {
            query: {
              ...(isChecksum(trimmed) ? { checksum: trimmed } : { q: trimmed || undefined }),
              repository: repository || undefined,
              cursor: pageParam,
              limit: 50,
            },
          },
        }),
      ),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
}

export function useComponent(id: number) {
  return useQuery({
    queryKey: ["component", id],
    queryFn: () => unwrap(api.GET("/components/{id}", { params: { path: { id } } })),
    enabled: Number.isFinite(id),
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
