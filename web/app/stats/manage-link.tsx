"use client";

import { useState } from "react";
import { Link2, Power, PowerOff, Trash2 } from "lucide-react";
import { toast } from "sonner";

import { useAccount } from "@/components/account";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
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

import {
  deleteLink,
  updateLink,
  type Credentials,
  type LinkInfo,
} from "@/lib/api";
import { removeRecent, updateRecent, useRecentLinks } from "@/lib/recent";

// Owner actions for one link. A signed-in owner needs nothing else; anyone else
// needs the admin token, which is filled in automatically when this browser is
// the one that created the link.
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
  const { getToken } = useAccount();
  const canManage = link.owned || token !== "";
  const credentials = async (): Promise<Credentials> =>
    link.owned ? { session: await getToken() } : { adminToken: token };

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
      const updated = await updateLink(link.code, await credentials(), {
        disabled: !link.disabled,
      });
      onChange(updated);
      toast.success(updated.disabled ? "Link disabled" : "Link enabled");
    });

  const retarget = () =>
    run(async () => {
      const updated = await updateLink(link.code, await credentials(), {
        url: destination,
      });
      onChange(updated);
      updateRecent(link.code, { target_url: updated.target_url });
      setDestination("");
      toast.success("Destination updated");
    });

  const remove = () =>
    run(async () => {
      await deleteLink(link.code, await credentials());
      removeRecent(link.code);
      toast.success("Link deleted");
      onDeleted();
    });

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">Manage this link</CardTitle>
        <CardDescription>
          {link.owned
            ? "This link belongs to your account."
            : "Needs the admin token you got when the link was created."}
          {!link.owned &&
            saved &&
            " This browser created the link, so it is filled in."}
        </CardDescription>
      </CardHeader>
      <CardContent className="max-w-xl space-y-4">
        {!link.owned && (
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
        )}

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
              disabled={busy || !canManage || !destination.trim()}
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
            disabled={busy || !canManage}
            onClick={toggle}
          >
            {link.disabled ? <Power /> : <PowerOff />}
            {link.disabled ? "Enable link" : "Disable link"}
          </Button>
          <AlertDialog>
            <AlertDialogTrigger
              render={
                <Button variant="destructive" disabled={busy || !canManage} />
              }
            >
              <Trash2 />
              Delete
            </AlertDialogTrigger>
            <AlertDialogContent>
              <div className="grid gap-1.5">
                <AlertDialogTitle className="break-all">
                  Delete /{link.code}?
                </AlertDialogTitle>
                <AlertDialogDescription>
                  This permanently deletes the short link and its analytics.
                  Anyone who opens it will get a &ldquo;not found&rdquo; page.
                </AlertDialogDescription>
              </div>
              {/* Cancel comes first so that it gets the focus on opening. */}
              <div className="flex justify-end gap-2">
                <AlertDialogClose render={<Button variant="outline" />}>
                  Cancel
                </AlertDialogClose>
                <AlertDialogClose
                  render={<Button variant="destructive" disabled={busy} />}
                  onClick={remove}
                >
                  Delete link
                </AlertDialogClose>
              </div>
            </AlertDialogContent>
          </AlertDialog>
        </div>
        <p className="text-muted-foreground text-xs">
          Disabling stops the redirect but keeps the short code and its
          analytics, so it can be switched back on. Deleting is permanent.
        </p>
      </CardContent>
    </Card>
  );
}
