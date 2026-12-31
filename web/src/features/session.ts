import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { ApiError, api, unwrap, type SessionInfo } from "@/api/client";

export const sessionKey = ["session"] as const;

export function useSession() {
  return useQuery({
    queryKey: sessionKey,
    queryFn: async (): Promise<SessionInfo | null> => {
      try {
        return await unwrap(api.GET("/session"));
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) return null;
        throw e;
      }
    },
    staleTime: 60_000,
  });
}

export const systemInfoKey = ["system-info"] as const;

export function oidcLoginUrl(next: string): string {
  return `/api/v1/auth/oidc/login?${new URLSearchParams({ redirect: next }).toString()}`;
}

export function useSystemInfo() {
  return useQuery({
    queryKey: systemInfoKey,
    queryFn: () => unwrap(api.GET("/system/info")),
    staleTime: Infinity,
  });
}

export function useLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { username: string; password: string }) => unwrap(api.POST("/session", { body })),
    onSuccess: (session) => {
      qc.clear();
      qc.setQueryData(sessionKey, session);
    },
  });
}

export function useLogout() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => unwrap(api.DELETE("/session")),
    onSettled: () => {
      qc.clear();
      qc.setQueryData(sessionKey, null);
    },
  });
}

export function useChangePassword() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { current_password: string; new_password: string }) =>
      unwrap(api.PUT("/session/password", { body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: sessionKey }),
  });
}
