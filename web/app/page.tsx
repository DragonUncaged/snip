"use client";

import { useState } from "react";
import Link from "next/link";
import {
  Scissors,
  Copy,
  Check,
  BarChart3,
  Download,
  QrCode,
  ExternalLink,
  KeyRound,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Separator } from "@/components/ui/separator";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";

import { createLink, type LinkInfo } from "@/lib/api";
import { removeRecent, saveRecent, useRecentLinks } from "@/lib/recent";

const EXPIRY_OPTIONS = [
  { label: "Never", minutes: 0 },
  { label: "1 hour", minutes: 60 },
  { label: "24 hours", minutes: 60 * 24 },
  { label: "7 days", minutes: 60 * 24 * 7 },
  { label: "30 days", minutes: 60 * 24 * 30 },
] as const;

function CopyButton({ text, label }: { text: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <Button
      variant="outline"
      size="sm"
      onClick={async () => {
        await navigator.clipboard.writeText(text);
        setCopied(true);
        toast.success("Copied to clipboard");
        setTimeout(() => setCopied(false), 1500);
      }}
    >
      {copied ? <Check /> : <Copy />}
      {label}
    </Button>
  );
}

export default function Home() {
  const [url, setUrl] = useState("");
  const [alias, setAlias] = useState("");
  const [expiry, setExpiry] = useState(0);
  const [maxClicks, setMaxClicks] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<LinkInfo | null>(null);
  const recent = useRecentLinks();

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!url.trim() || busy) return;
    setBusy(true);
    try {
      const link = await createLink({
        url,
        alias: alias.trim() || undefined,
        expires_in_minutes: expiry || undefined,
        max_clicks: maxClicks ? Number(maxClicks) : undefined,
      });
      setResult(link);
      saveRecent({
        code: link.code,
        short_url: link.short_url,
        target_url: link.target_url,
        admin_token: link.admin_token,
        created_at: link.created_at,
      });
      setUrl("");
      setAlias("");
      setMaxClicks("");
      setExpiry(0);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Something went wrong");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto w-full max-w-2xl px-4 pb-24">
      <header className="flex items-center justify-between py-6">
        <div className="flex items-center gap-2 font-semibold text-lg">
          <Scissors className="size-5" />
          Snip
        </div>
        <Button variant="ghost" size="sm" render={<Link href="/stats" />}>
          <BarChart3 />
          Stats
        </Button>
      </header>

      <section className="pt-12 pb-10 text-center">
        <h1 className="text-4xl sm:text-5xl font-bold tracking-tight">
          Tiny links, big signal.
        </h1>
        <p className="text-muted-foreground mt-4 text-lg">
          Shorten URLs, brand them, set expiry — then watch every click land.
          QR code included, no account needed.
        </p>
      </section>

      <Card>
        <CardContent>
          <form onSubmit={onSubmit} className="space-y-4">
            <div className="flex gap-2">
              <Input
                placeholder="Paste a long URL — https://…"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                autoFocus
                required
                className="h-11"
              />
              <Button type="submit" disabled={busy} className="h-11 px-6">
                {busy ? "Snipping…" : "Snip it"}
              </Button>
            </div>

            <Accordion>
              <AccordionItem value="options" className="border-none">
                <AccordionTrigger className="text-sm text-muted-foreground py-1">
                  Custom alias, expiry &amp; click limit
                </AccordionTrigger>
                <AccordionContent className="space-y-4 pt-3">
                  <div className="grid gap-2">
                    <Label htmlFor="alias">Custom alias</Label>
                    <Input
                      id="alias"
                      placeholder="e.g. my-launch (3–32 chars, a-z 0-9 - _)"
                      value={alias}
                      onChange={(e) => setAlias(e.target.value)}
                    />
                  </div>
                  <div className="grid gap-2">
                    <Label>Expires</Label>
                    <div className="flex flex-wrap gap-2">
                      {EXPIRY_OPTIONS.map((o) => (
                        <Button
                          key={o.label}
                          type="button"
                          size="sm"
                          variant={expiry === o.minutes ? "default" : "outline"}
                          onClick={() => setExpiry(o.minutes)}
                        >
                          {o.label}
                        </Button>
                      ))}
                    </div>
                  </div>
                  <div className="grid gap-2">
                    <Label htmlFor="maxclicks">
                      Max clicks{" "}
                      <span className="text-muted-foreground font-normal">
                        (link dies after N visits)
                      </span>
                    </Label>
                    <Input
                      id="maxclicks"
                      type="number"
                      min={1}
                      placeholder="Unlimited"
                      value={maxClicks}
                      onChange={(e) => setMaxClicks(e.target.value)}
                      className="max-w-40"
                    />
                  </div>
                </AccordionContent>
              </AccordionItem>
            </Accordion>
          </form>
        </CardContent>
      </Card>

      {result && (
        <Card className="mt-6 border-primary/40">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              Your link is live
              {result.expires_at && <Badge variant="secondary">expiring</Badge>}
              {result.max_clicks && (
                <Badge variant="secondary">{result.max_clicks} clicks max</Badge>
              )}
            </CardTitle>
            <CardDescription>
              Anyone opening the short link lands on{" "}
              <span className="break-all">{result.target_url}</span>
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap items-center gap-2">
              <a
                href={result.short_url}
                target="_blank"
                rel="noreferrer"
                className="font-mono text-lg text-primary underline-offset-4 hover:underline break-all"
              >
                {result.short_url.replace(/^https?:\/\//, "")}
              </a>
              <CopyButton text={result.short_url} label="Copy" />
              <Button
                variant="outline"
                size="sm"
                render={<Link href={`/stats?c=${result.code}`} />}
              >
                <BarChart3 />
                Stats
              </Button>
            </div>

            <Separator />

            <div className="flex flex-wrap items-start gap-6">
              <div className="space-y-2">
                <div className="text-sm text-muted-foreground flex items-center gap-1.5">
                  <QrCode className="size-4" /> Scan or download
                </div>
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img
                  src={`${result.qr_url}?size=240`}
                  alt={`QR code for ${result.short_url}`}
                  width={120}
                  height={120}
                  className="rounded-md border bg-white p-1"
                />
                <Button
                  variant="outline"
                  size="sm"
                  render={
                    <a
                      href={`${result.qr_url}?size=1024`}
                      download={`snip-${result.code}.png`}
                    />
                  }
                >
                  <Download />
                  PNG
                </Button>
              </div>
              {result.admin_token && (
                <div className="flex-1 min-w-60 space-y-2">
                  <div className="text-sm text-muted-foreground flex items-center gap-1.5">
                    <KeyRound className="size-4" /> Admin token
                  </div>
                  <div className="flex items-center gap-2">
                    <code className="text-xs bg-muted px-2 py-1.5 rounded break-all">
                      {result.admin_token}
                    </code>
                    <CopyButton text={result.admin_token} />
                  </div>
                  <p className="text-xs text-muted-foreground">
                    Save this — it&apos;s the only way to edit, disable or
                    delete the link later. It&apos;s also kept in this
                    browser&apos;s local storage.
                  </p>
                </div>
              )}
            </div>
          </CardContent>
        </Card>
      )}

      {recent.length > 0 && (
        <Card className="mt-6">
          <CardHeader>
            <CardTitle>Recent links</CardTitle>
            <CardDescription>
              Stored only in this browser — clear your storage and they&apos;re
              gone from here (not from the internet).
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-1">
            {recent.map((l) => (
              <div
                key={l.code}
                className="flex items-center gap-2 rounded-md px-2 py-1.5 hover:bg-muted/50"
              >
                <div className="flex-1 min-w-0">
                  <a
                    href={l.short_url}
                    target="_blank"
                    rel="noreferrer"
                    className="font-mono text-sm text-primary hover:underline underline-offset-4"
                  >
                    /{l.code}
                  </a>
                  <div className="text-xs text-muted-foreground truncate">
                    {l.target_url}
                  </div>
                </div>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  render={<Link href={`/stats?c=${l.code}`} />}
                  aria-label="Stats"
                >
                  <BarChart3 />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label="Open"
                  render={
                    <a href={l.short_url} target="_blank" rel="noreferrer" />
                  }
                >
                  <ExternalLink />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label="Remove from this list"
                  onClick={() => removeRecent(l.code)}
                >
                  <Trash2 />
                </Button>
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      <footer className="mt-16 text-center text-xs text-muted-foreground">
        Snip — a URL shortener built with Go, Postgres &amp; Next.js.
      </footer>
    </div>
  );
}
