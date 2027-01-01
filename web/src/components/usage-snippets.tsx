import { useState } from "react";
import { useTranslation } from "react-i18next";

import { CodeBlock } from "@/components/copy-button";
import type { UsageSnippet } from "@/formats/types";
import { cn } from "@/lib/utils";

export function UsageSnippets({ snippets }: { snippets: UsageSnippet[] }) {
  const { t } = useTranslation();
  const [selected, setSelected] = useState(snippets[0]?.id ?? "");
  const current = snippets.find((s) => s.id === selected) ?? snippets[0];
  if (!current) return null;
  return (
    <div className="grid gap-2">
      {snippets.length > 1 ? (
        <div role="tablist" className="flex flex-wrap gap-1">
          {snippets.map((s) => (
            <button
              key={s.id}
              type="button"
              role="tab"
              aria-selected={s.id === current.id}
              className={cn(
                "rounded-md px-3 py-1 text-sm",
                s.id === current.id ? "bg-secondary font-medium" : "text-muted-foreground hover:bg-accent",
              )}
              onClick={() => setSelected(s.id)}
            >
              {t(s.labelKey)}
            </button>
          ))}
        </div>
      ) : null}
      <div role={snippets.length > 1 ? "tabpanel" : undefined}>
        <CodeBlock code={current.code} />
      </div>
    </div>
  );
}
