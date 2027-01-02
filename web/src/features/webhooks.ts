import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, unwrap, type Schemas } from "@/api/client";

export type Webhook = Schemas["Webhook"];
export type WebhookInput = Schemas["WebhookInput"];
export type WebhookEventType = Schemas["WebhookEventType"];

export const WEBHOOK_EVENTS: WebhookEventType[] = [
  "asset.published",
  "asset.deleted",
  "asset.restored",
  "asset.purged",
  "version.purged",
  "version.deleted",
  "version.restored",
  "version.deprecated",
  "version.undeprecated",
];

export function toWebhookInput(w: Webhook): WebhookInput {
  return {
    name: w.name,
    url: w.url,
    events: w.events,
    repository: w.repository,
    package_pattern: w.package_pattern,
    enabled: w.enabled,
  };
}

export function useWebhooks() {
  return useQuery({
    queryKey: ["webhooks"],
    queryFn: async () => (await unwrap(api.GET("/webhooks"))).items,
  });
}

export function useCreateWebhook() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: WebhookInput) => unwrap(api.POST("/webhooks", { body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["webhooks"] }),
  });
}

export function useUpdateWebhook() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: WebhookInput }) =>
      unwrap(api.PUT("/webhooks/{id}", { params: { path: { id } }, body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["webhooks"] }),
  });
}

export function useDeleteWebhook() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => unwrap(api.DELETE("/webhooks/{id}", { params: { path: { id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["webhooks"] }),
  });
}

export function useTestWebhook() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => unwrap(api.POST("/webhooks/{id}/test", { params: { path: { id } } })),
    onSuccess: (_data, id) => qc.invalidateQueries({ queryKey: ["webhook-deliveries", id] }),
  });
}

export function useDeliveries(id: number | null) {
  return useInfiniteQuery({
    queryKey: ["webhook-deliveries", id],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET("/webhooks/{id}/deliveries", {
          params: { path: { id: id ?? 0 }, query: { cursor: pageParam, limit: 20 } },
        }),
      ),
    getNextPageParam: (last) => last.next_cursor || undefined,
    enabled: id !== null,
  });
}
