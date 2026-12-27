"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import {
  Scissors,
  Search,
  MousePointerClick,
  Users,
  CalendarPlus,
  Timer,
  ExternalLink,
} from "lucide-react";
import { toast } from "sonner";
import { Bar, BarChart, CartesianGrid, XAxis } from "recharts";

import { AccountButton, useAccount } from "@/components/account";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from "@/components/ui/chart";

import {
  extractCode,
  fetchStats,
  type LinkInfo,
  type LinkStats,
  type NameCount,
} from "@/lib/api";
import { formatDateTime, formatTime } from "@/lib/format";

import { ManageLink } from "./manage-link";

const chartConfig = {
  clicks: { label: "Clicks", color: "var(--chart-1)" },
} satisfies ChartConfig;

function StatCard({
  icon: Icon,
  label,
  value,
  detail,
}: {
  icon: React.ElementType;
  label: string;
  value: React.ReactNode;
  /** A smaller second line under the value. */
  detail?: React.ReactNode;
}) {
  return (
    <Card className="py-4">
      <CardContent className="px-4">
        <div className="text-muted-foreground flex items-center gap-1.5 text-xs">
          <Icon className="size-3.5" />
          {label}
        </div>
        <div className="mt-1 text-2xl font-semibold tabular-nums">{value}</div>
        {detail && (
          <div className="text-muted-foreground text-xs tabular-nums">
            {detail}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

function Breakdown({ title, rows }: { title: string; rows: NameCount[] }) {
  const max = Math.max(1, ...rows.map((r) => r.count));
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{title}</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2">
        {rows.length === 0 && (
          <p className="text-muted-foreground text-sm">No data yet.</p>
        )}
        {rows.map((r) => (
          <div key={r.name} className="space-y-1">
            <div className="flex justify-between gap-2 text-sm">
              <span className="truncate">{r.name}</span>
              <span className="text-muted-foreground tabular-nums">
                {r.count}
              </span>
            </div>
            <div className="bg-muted h-1.5 rounded-full">
              <div
                className="bg-primary/70 h-1.5 rounded-full"
                style={{ width: `${(r.count / max) * 100}%` }}
              />
            </div>
          </div>
        ))}
      </CardContent>
    </Card>
  );
}

function statusOf(link: LinkInfo): { label: string; active: boolean } {
  if (link.disabled) return { label: "Disabled", active: false };
  if (link.expires_at && new Date(link.expires_at) < new Date())
    return { label: "Expired", active: false };
  if (link.max_clicks && link.click_count >= link.max_clicks)
    return { label: "Click limit reached", active: false };
  return { label: "Active", active: true };
}

type StatsData = { link: LinkInfo; stats: LinkStats };

function StatsInner() {
  const params = useSearchParams();
  const router = useRouter();
  const code = extractCode(params.get("c") ?? "");
  const { getToken } = useAccount();

  const [query, setQuery] = useState(code);
  const [attempt, setAttempt] = useState(0);

  // Each result is tagged with the request it answers. That makes "loading"
  // derived state, and a slow response to an older lookup is simply ignored.
  const requestKey = code ? `${code}#${attempt}` : "";
  const [result, setResult] = useState<{
    key: string;
    data: StatsData | null;
  }>({ key: "", data: null });

  // Stats are public, so this does not wait for sign-in. getToken changes once
  // the account is known, and the repeat request then learns whether the link
  // is the user's own; the key is the same, so nothing flickers.
  useEffect(() => {
    if (!code) return;
    let stale = false;
    getToken()
      .then((session) => fetchStats(code, { session }))
      .then((data) => {
        if (!stale) setResult({ key: requestKey, data });
      })
      .catch((err) => {
        if (stale) return;
        setResult({ key: requestKey, data: null });
        toast.error(
          err instanceof Error ? err.message : "Could not load stats"
        );
      });
    return () => {
      stale = true;
    };
  }, [code, requestKey, getToken]);

  const loading = requestKey !== "" && result.key !== requestKey;
  const data = result.key === requestKey ? result.data : null;

  const status = data ? statusOf(data.link) : null;

  return (
    <div className="mx-auto w-full max-w-4xl px-4 pb-24">
      <header className="flex items-center justify-between py-6">
        <Link
          href="/"
          className="flex items-center gap-2 text-lg font-semibold"
        >
          <Scissors className="size-5" />
          Snip
        </Link>
        <AccountButton />
      </header>

      <section className="pt-6 pb-8">
        <h1 className="text-3xl font-bold tracking-tight">Link analytics</h1>
        <p className="text-muted-foreground mt-2">
          Paste a short link or its code to see how it&apos;s doing.
        </p>
        <form
          className="mt-4 flex max-w-xl gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            const next = extractCode(query);
            if (!next) return;
            setQuery(next);
            if (next === code) {
              setAttempt((n) => n + 1);
            } else {
              router.replace(`/stats?c=${encodeURIComponent(next)}`);
            }
          }}
        >
          <Input
            placeholder="e.g. 3hjqdTL or the full short URL"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <Button type="submit" disabled={loading}>
            <Search />
            Look up
          </Button>
        </form>
      </section>

      {loading && (
        <div className="space-y-4">
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            {[...Array(4)].map((_, i) => (
              <Skeleton key={i} className="h-24 rounded-xl" />
            ))}
          </div>
          <Skeleton className="h-72 rounded-xl" />
        </div>
      )}

      {data && status && !loading && (
        <div className="space-y-6">
          <Card>
            <CardContent className="flex flex-wrap items-center gap-3">
              <a
                href={data.link.short_url}
                target="_blank"
                rel="noreferrer"
                className="text-primary font-mono text-lg underline-offset-4 hover:underline"
              >
                {data.link.short_url.replace(/^https?:\/\//, "")}
              </a>
              <Badge variant={status.active ? "default" : "destructive"}>
                {status.label}
              </Badge>
              {data.link.is_custom && (
                <Badge variant="secondary">custom alias</Badge>
              )}
              <span className="text-muted-foreground flex min-w-0 items-center gap-1 text-sm">
                <ExternalLink className="size-3.5 shrink-0" />
                <span className="truncate">{data.link.target_url}</span>
              </span>
            </CardContent>
          </Card>

          <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            <StatCard
              icon={MousePointerClick}
              label="Total clicks"
              value={data.stats.total_clicks}
            />
            <StatCard
              icon={Users}
              label="Unique visitors"
              value={data.stats.unique_visitors}
            />
            <StatCard
              icon={CalendarPlus}
              label="Created"
              value={
                <span className="text-lg">
                  {new Date(data.link.created_at).toLocaleDateString()}
                </span>
              }
            />
            <StatCard
              icon={Timer}
              label={data.link.max_clicks ? "Clicks left" : "Expires"}
              value={
                <span className="text-lg">
                  {data.link.max_clicks
                    ? Math.max(
                        0,
                        data.link.max_clicks - data.link.click_count
                      )
                    : data.link.expires_at
                      ? new Date(data.link.expires_at).toLocaleDateString()
                      : "Never"}
                </span>
              }
              detail={
                data.link.expires_at &&
                (data.link.max_clicks
                  ? `Expires ${formatDateTime(data.link.expires_at)}`
                  : formatTime(data.link.expires_at))
              }
            />
          </div>

          <Card>
            <CardHeader>
              <CardTitle>Last 30 days</CardTitle>
              <CardDescription>Clicks per day (UTC)</CardDescription>
            </CardHeader>
            <CardContent>
              <ChartContainer config={chartConfig} className="h-64 w-full">
                <BarChart data={data.stats.series}>
                  <CartesianGrid vertical={false} />
                  <XAxis
                    dataKey="date"
                    tickLine={false}
                    axisLine={false}
                    tickMargin={8}
                    minTickGap={24}
                    tickFormatter={(v: string) => v.slice(5)}
                  />
                  <ChartTooltip content={<ChartTooltipContent />} />
                  <Bar
                    dataKey="clicks"
                    fill="var(--color-clicks)"
                    radius={[4, 4, 0, 0]}
                  />
                </BarChart>
              </ChartContainer>
            </CardContent>
          </Card>

          <div className="grid gap-4 sm:grid-cols-2">
            <Breakdown title="Referrers" rows={data.stats.referrers} />
            <Breakdown title="Countries" rows={data.stats.countries} />
            <Breakdown title="Devices" rows={data.stats.devices} />
            <Breakdown title="Browsers" rows={data.stats.browsers} />
          </div>

          <ManageLink
            key={data.link.code}
            link={data.link}
            onChange={(link) =>
              setResult({ key: requestKey, data: { ...data, link } })
            }
            onDeleted={() => {
              setQuery("");
              // In the static export router.replace() ignores a change that
              // only drops the query. Next keeps useSearchParams in step with
              // the history API, so this clears the page.
              window.history.replaceState(null, "", "/stats");
            }}
          />
        </div>
      )}
    </div>
  );
}

export default function StatsPage() {
  return (
    <Suspense fallback={null}>
      <StatsInner />
    </Suspense>
  );
}
