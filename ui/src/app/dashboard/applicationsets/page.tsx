"use client";

import { Suspense, useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { createPromiseClient } from "@connectrpc/connect";
import { createTransport } from "@/lib/transport";
import {
  ArrowRight,
  FolderTree,
  RefreshCw,
  Rocket,
} from "lucide-react";

import { Card, CardContent } from "@/components/ui/card";
import { StatusBadge } from "@/components/ui/status-badge";
import { isRollingSyncActive } from "@/components/dashboard/applicationset-rolling-sync";

import { PaprikaService } from "@/gen/paprika/v1/api_connect";
import type { ApplicationSet } from "@/gen/paprika/v1/api_pb";
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"
import { ConsoleButton } from "@/components/ui/console-button"

const transport = createTransport();
const client = createPromiseClient(PaprikaService, transport);

function SkeletonCard() {
  return (
    <Card>
      <CardContent className="space-y-3 pt-4">
        <div className="flex items-start justify-between">
          <div className="space-y-2">
            <div className="h-4 w-32 rounded bg-muted animate-pulse" />
            <div className="h-3 w-24 rounded bg-muted animate-pulse" />
          </div>
          <div className="h-5 w-20 rounded-[4px] bg-muted animate-pulse" />
        </div>
      </CardContent>
    </Card>
  );
}

function ApplicationSetList() {
  const [sets, setSets] = useState<ApplicationSet[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const fetchData = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await client.listApplicationSets({});
      setSets(res.applicationsets ?? []);
    } catch (err) {
      setError("Failed to load application sets");
      console.error(err);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    fetchData();
  }, [fetchData]);

  return (
    <div>
      <PageHead
        title="Application sets"
        say="One definition makes many applications and keeps them the same."
        actions={
          <ConsoleButton onClick={fetchData} disabled={loading}>
            <RefreshCw aria-hidden className={`size-3.5 ${loading ? "motion-safe:animate-spin" : ""}`} />
            Refresh
          </ConsoleButton>
        }
      />
      <PageBody>

      {error && (
        <div className="rounded-[4px] border border-destructive/20 bg-destructive/5 px-4 py-3 text-sm text-destructive">
          {error}
        </div>
      )}

      {loading ? (
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {[1, 2, 3].map((i) => (
            <SkeletonCard key={i} />
          ))}
        </div>
      ) : sets.length === 0 ? (
        <Card>
          <CardContent className="flex flex-col items-center gap-2 py-12 text-center">
            <div className="flex size-12 items-center justify-center rounded-[4px] bg-muted">
              <FolderTree className="size-5 text-muted-foreground" />
            </div>
            <p className="text-sm font-medium">No application sets yet</p>
            <p className="text-note text-muted-foreground">
              Create an ApplicationSet resource to generate Applications from templates
            </p>
          </CardContent>
        </Card>
      ) : (
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {sets.map((set) => {
            const detailHref = `/dashboard/applicationsets/detail?namespace=${encodeURIComponent(set.namespace)}&name=${encodeURIComponent(set.name)}`;
            return (
              <Card
                key={`${set.namespace}/${set.name}`}
                className="group transition-all duration-200 hover:ring-primary/30 hover:shadow-dropdown hover:shadow-primary/5"
              >
                <CardContent className="space-y-4 pt-4">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex-1">
                      <h3 className="truncate font-mono text-sm font-medium group-hover:text-primary">
                        {set.name}
                      </h3>
                      <p className="mt-0.5 text-note text-muted-foreground">
                        ns/{set.namespace}
                      </p>
                    </div>
                    <StatusBadge status={set.phase} />
                  </div>

                  <div className="flex items-center gap-1.5 rounded-[4px] bg-inset px-2.5 py-2">
                    <Rocket className="size-3.5 text-muted-foreground" />
                    <div className="min-w-0 flex-1">
                      <p className="text-meta text-muted-foreground">Applications</p>
                      <p className="truncate font-mono text-note font-medium">
                        {set.applications}
                      </p>
                    </div>
                  </div>

                  {isRollingSyncActive(set.rollingSync) && set.rollingSync ? (
                    <div
                      data-testid={`applicationset-rollingsync-badge-${set.name}`}
                      className="flex flex-wrap items-center justify-between gap-1.5 rounded-[4px] border border-rule bg-inset px-2.5 py-1.5 font-mono text-meta"
                    >
                      <span className="font-semibold text-foreground">
                        RollingSync · Step {set.rollingSync.step}
                      </span>
                      <span className="truncate text-muted-foreground">
                        {set.rollingSync.waitingFor
                          ? `waiting on ${set.rollingSync.waitingFor}`
                          : `${set.rollingSync.pending.length} pending`}
                      </span>
                    </div>
                  ) : null}

                  <Link
                    href={detailHref}
                    className="inline-flex w-full items-center justify-center gap-1 rounded-[4px] border border-rule-faint bg-background px-2 py-1.5 text-note font-medium text-foreground transition-colors hover:bg-accent hover:text-accent-foreground"
                  >
                    View
                    <ArrowRight className="size-3" />
                  </Link>
                </CardContent>
              </Card>
            );
          })}
        </div>
      )}
      </PageBody>
    </div>
  );
}

export default function ApplicationSetsPage() {
  return (
    <Suspense
      fallback={<PageLoading title="Application sets">Reading application sets</PageLoading>}
    >
      <ApplicationSetList />
    </Suspense>
  );
}
