import type { Repository } from "@/api/client";
import { useNamespaces } from "@/features/namespaces";
import { useSession } from "@/features/session";

import { internalPrefixes, modulePrefixes } from "./module";

export function useInternalPrefixes(repo: Repository, repos: Repository[] | undefined): string[] {
  const session = useSession();
  const namespaces = useNamespaces("approved", !!session.data);
  const allowed = internalPrefixes(repo, repos);
  if (allowed.length) return allowed;
  return modulePrefixes((namespaces.data ?? []).filter((n) => n.format === "go").map((n) => n.prefix));
}
