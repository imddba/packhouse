import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, unwrap, type Repository, type Schemas } from "@/api/client";

export type MigrationJob = Schemas["MigrationJob"];
export type MigrationJobInput = Schemas["MigrationJobInput"];
export type MigrationJobStatus = Schemas["MigrationJobStatus"];
export type MigrationItemStatus = Schemas["MigrationItemStatus"];
export type MigrationCounters = Schemas["MigrationCounters"];
export type MigrationState = Schemas["MigrationState"];
export type NexusConnection = Schemas["NexusConnection"];
export type NexusRepository = Schemas["NexusRepository"];
export type RepositoryMigrationInput = Schemas["RepositoryMigrationInput"];

export const MIGRATION_STATES: MigrationState[] = ["passthrough", "dual_read", "local"];
export const ITEM_STATUSES: MigrationItemStatus[] = ["imported", "skipped", "failed"];
export const REFRESH_MS = 3000;

export function isActive(status: MigrationJobStatus | undefined): boolean {
  return status === "queued" || status === "running";
}

export function useMigrations() {
  return useInfiniteQuery({
    queryKey: ["migrations"],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(api.GET("/migrations", { params: { query: { cursor: pageParam, limit: 50 } } })),
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: (query) =>
      query.state.data?.pages.some((p) => p.items.some((j) => isActive(j.status))) ? REFRESH_MS : false,
  });
}

export function useMigration(id: number) {
  return useQuery({
    queryKey: ["migrations", id],
    queryFn: () => unwrap(api.GET("/migrations/{id}", { params: { path: { id } } })),
    refetchInterval: (query) => (isActive(query.state.data?.status) ? REFRESH_MS : false),
  });
}

export function useMigrationItems(id: number, status: MigrationItemStatus | "", active: boolean) {
  return useInfiniteQuery({
    queryKey: ["migration-items", id, status],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET("/migrations/{id}/items", {
          params: { path: { id }, query: { status: status || undefined, cursor: pageParam, limit: 50 } },
        }),
      ),
    getNextPageParam: (last) => last.next_cursor || undefined,
    refetchInterval: active ? REFRESH_MS : false,
  });
}

export function useConnectNexus() {
  return useMutation({
    mutationFn: async (body: NexusConnection) =>
      (await unwrap(api.POST("/migrations/connect", { body }))).items,
  });
}

export function useCreateMigration() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: MigrationJobInput) => unwrap(api.POST("/migrations", { body })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["migrations"] });
      void qc.invalidateQueries({ queryKey: ["repositories"] });
    },
  });
}

function useJobAction(path: "/migrations/{id}/cancel" | "/migrations/{id}/resume") {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => unwrap(api.POST(path, { params: { path: { id } } })),
    onSuccess: (job) => {
      qc.setQueryData(["migrations", job.id], job);
      void qc.invalidateQueries({ queryKey: ["migrations"] });
      void qc.invalidateQueries({ queryKey: ["migration-items", job.id] });
    },
  });
}

export function useCancelMigration() {
  return useJobAction("/migrations/{id}/cancel");
}

export function useResumeMigration() {
  return useJobAction("/migrations/{id}/resume");
}

export function useSetRepositoryMigration(name: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: RepositoryMigrationInput): Promise<Repository> =>
      unwrap(api.PUT("/repositories/{name}/migration", { params: { path: { name } }, body })),
    onSuccess: (repo) => {
      qc.setQueryData(["repositories", name], repo);
      void qc.invalidateQueries({ queryKey: ["repositories"], exact: true });
    },
  });
}
