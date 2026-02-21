"use client";

import { useState } from "react";
import { Link2, Power, PowerOff, Trash2 } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

import { deleteLink, updateLink, type LinkInfo } from "@/lib/api";
import { removeRecent, updateRecent, useRecentLinks } from "@/lib/recent";

// Owner actions for one link. Everything here needs the admin token, which is
// filled in automatically when this browser is the one that created the link.
export function ManageLink({
  link,
  onChange,
  onDeleted,
}: {
  link: LinkInfo;
  onChange: (link: LinkInfo) => void;
  onDeleted: () => void;
}) {
  const saved =
    useRecentLinks().find((l) => l.code === link.code)?.admin_token ?? "";
  const [typed, setTyped] = useState<string | null>(null);
  const token = (typed ?? saved).trim();

  const [destination, setDestination] = useState("");
  const [busy, setBusy] = useState(false);

  async function run(action: () => Promise<void>) {
    setBusy(true);
    try {
      await action();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Something went wrong");
    } finally {
      setBusy(false);
    }
  }

  const toggle = () =>
    run(async () => {
      const updated = await updateLink(link.code, token, {
        disabled: !link.disabled,
      });
      onChange(updated);
      toast.success(updated.disabled ? "Link disabled" : "Link enabled");
    });

  const retarget = () =>
    run(async () => {
      const updated = await updateLink(link.code, token, { url: destination });
      onChange(updated);
      updateRecent(link.code, { target_url: updated.target_url });
      setDestination("");
      toast.success("Destination updated");
    });

  const remove = () =>
    run(async () => {
      await deleteLink(link.code, token);
      removeRecent(link.code);
      toast.success("Link deleted");
      onDeleted();
    });

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">Manage this link</CardTitle>
        <CardDescription>
          Needs the admin token you got when the link was created.
          {saved && " This browser created the link, so it is filled in."}
        </CardDescription>
      </CardHeader>
      <CardContent className="max-w-xl space-y-4">
        <div className="grid gap-2">
          <Label htmlFor="admin-token">Admin token</Label>
          <Input
            id="admin-token"
            className="font-mono"
            placeholder="Admin token"
            autoComplete="off"
            spellCheck={false}
            value={typed ?? saved}
            onChange={(e) => setTyped(e.target.value)}
          />
        </div>

        <form
          className="grid gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            retarget();
          }}
        >
          <Label htmlFor="destination">New destination</Label>
          <div className="flex gap-2">
            <Input
              id="destination"
              placeholder={link.target_url}
              value={destination}
              onChange={(e) => setDestination(e.target.value)}
            />
            <Button
              type="submit"
              variant="outline"
              disabled={busy || !token || !destination.trim()}
            >
              <Link2 />
              Update
            </Button>
          </div>
        </form>

        <Separator />

        <div className="flex flex-wrap gap-2">
          <Button
            variant="outline"
            disabled={busy || !token}
            onClick={toggle}
          >
            {link.disabled ? <Power /> : <PowerOff />}
            {link.disabled ? "Enable link" : "Disable link"}
          </Button>
          <Button
            variant="destructive"
            disabled={busy || !token}
            onClick={remove}
          >
            <Trash2 />
            Delete
          </Button>
        </div>
        <p className="text-muted-foreground text-xs">
          Disabling stops the redirect but keeps the short code and its
          analytics, so it can be switched back on. Deleting is permanent.
        </p>
      </CardContent>
    </Card>
  );
}
