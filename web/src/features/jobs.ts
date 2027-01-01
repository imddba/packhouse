import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { ApiError, api, unwrap, type Schemas } from "@/api/client";

export type Job = Schemas["Job"];
export type ReindexInput = Schemas["ReindexInput"];

export const REINDEX_JOB = "reindex";

export function useJobs() {
  return useQuery({
    queryKey: ["jobs"],
    queryFn: async () => (await unwrap(api.GET("/jobs"))).items,
    refetchInterval: 15_000,
  });
}

export function useRunJob() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (job: string) => unwrap(api.POST("/jobs/{job}/run", { params: { path: { job } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["jobs"] }),
  });
}

export function useReindex() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ReindexInput) => unwrap(api.POST("/reindex", { body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["jobs"] }),
  });
}

export function useOrphanReport() {
  return useQuery({
    queryKey: ["orphans"],
    queryFn: async () => {
      try {
        return await unwrap(api.GET("/orphans"));
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return null;
        throw e;
      }
    },
  });
}

export function useDeleteOrphans() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => unwrap(api.POST("/orphans/delete")),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["orphans"] }),
  });
}
