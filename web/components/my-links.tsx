"use client";

import { useEffect, useState } from "react";
import { toast } from "sonner";

import { useAccount } from "@/components/account";
import { LinkRow } from "@/components/link-row";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { listLinks, type LinkInfo } from "@/lib/api";

// The signed-in user's links, from the server. `latest` is the link created
// most recently on this page; a new one triggers a reload.
export function MyLinks({ latest }: { latest?: string }) {
  const { userId, getToken } = useAccount();
  // Tagged with its owner so one account's list never shows under another.
  const [loaded, setLoaded] = useState<{
    userId: string;
    links: LinkInfo[];
  } | null>(null);

  useEffect(() => {
    if (!userId) return;
    let stale = false;
    getToken()
      .then((session) => listLinks({ session }))
      .then(({ links }) => {
        if (!stale) setLoaded({ userId, links });
      })
      .catch((err) => {
        if (stale) return;
        toast.error(
          err instanceof Error ? err.message : "Could not load your links"
        );
      });
    return () => {
      stale = true;
    };
  }, [userId, getToken, latest]);

  if (!userId || loaded?.userId !== userId) return null;

  return (
    <Card className="mt-6">
      <CardHeader>
        <CardTitle>Your links</CardTitle>
        <CardDescription>
          {loaded.links.length > 0
            ? "Open a link's stats to edit, disable or delete it."
            : "Nothing here yet. Links you create will show up here on every device."}
        </CardDescription>
      </CardHeader>
      {loaded.links.length > 0 && (
        <CardContent className="space-y-1">
          {loaded.links.map((l) => (
            <LinkRow key={l.code} link={l} />
          ))}
        </CardContent>
      )}
    </Card>
  );
}
