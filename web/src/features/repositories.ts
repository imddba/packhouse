import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, unwrap, type Repository, type RepositoryInput, type RepositoryUpdate } from "@/api/client";

export function versionPolicy(r: Repository) {
  return r.settings?.maven?.version_policy;
}

export function useRepositories() {
  return useQuery({
    queryKey: ["repositories"],
    queryFn: async () => (await unwrap(api.GET("/repositories"))).items,
  });
}

export function useRepository(name: string, enabled = true) {
  return useQuery({
    queryKey: ["repositories", name],
    queryFn: () => unwrap(api.GET("/repositories/{name}", { params: { path: { name } } })),
    enabled,
  });
}

export function useBrowse(name: string, path: string) {
  return useInfiniteQuery({
    queryKey: ["browse", name, path],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET("/repositories/{name}/browse", {
          params: { path: { name }, query: { path, cursor: pageParam, limit: 200 } },
        }),
      ),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
}

export function useSaveRepository(existing?: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: RepositoryInput): Promise<Repository> => {
      if (existing) {
        const { name: _name, format: _format, type: _type, ...update } = input;
        return unwrap(
          api.PUT("/repositories/{name}", {
            params: { path: { name: existing } },
            body: update as RepositoryUpdate,
          }),
        );
      }
      return unwrap(api.POST("/repositories", { body: input }));
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: ["repositories"] }),
  });
}

export function useDeleteRepository() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (name: string) => unwrap(api.DELETE("/repositories/{name}", { params: { path: { name } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["repositories"] }),
  });
}

function canUpload(r: Repository): boolean {
  if (!r.can_write) return false;
  if (r.type === "group") return !!r.write_member && (r.format === "maven" || r.format === "go");
  if (r.type !== "hosted" || r.write_policy === "read_only") return false;
  if (r.format === "go") return true;
  return r.format === "maven" && versionPolicy(r) !== "snapshot";
}

export function uploadTargets(repos: Repository[] | undefined): Repository[] {
  return (repos ?? []).filter(canUpload);
}
