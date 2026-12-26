import Link from "next/link";
import { BarChart3, ExternalLink } from "lucide-react";

import { Button } from "@/components/ui/button";

export function LinkRow({
  link,
  children,
}: {
  link: { code: string; short_url: string; target_url: string };
  /** Extra actions, shown after the standard ones. */
  children?: React.ReactNode;
}) {
  return (
    <div className="flex items-center gap-2 rounded-md px-2 py-1.5 hover:bg-muted/50">
      <div className="flex-1 min-w-0">
        <a
          href={link.short_url}
          target="_blank"
          rel="noreferrer"
          className="font-mono text-sm text-primary hover:underline underline-offset-4"
        >
          /{link.code}
        </a>
        <div className="text-xs text-muted-foreground truncate">
          {link.target_url}
        </div>
      </div>
      <Button
        variant="ghost"
        size="icon-sm"
        render={<Link href={`/stats?c=${link.code}`} />}
        aria-label="Stats"
      >
        <BarChart3 />
      </Button>
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label="Open"
        render={<a href={link.short_url} target="_blank" rel="noreferrer" />}
      >
        <ExternalLink />
      </Button>
      {children}
    </div>
  );
}
