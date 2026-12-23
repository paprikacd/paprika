"use client";

import { Suspense, useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { createPromiseClient } from "@connectrpc/connect";
import { createTransport } from "@/lib/transport";
import {
  FolderTree,
  RefreshCw,
  Rocket,
} from "lucide-react";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { StatusBadge } from "@/components/ui/status-badge";
import { ApplicationSetRollingSync } from "@/components/dashboard/applicationset-rolling-sync";

import { PaprikaService } from "@/gen/paprika/v1/api_connect";
import type { ApplicationSet } from "@/gen/paprika/v1/api_pb";
import { PageBody, PageHead, PageLoading } from "@/components/line/page-head"
import { ConsoleButton, consoleButtonClass } from "@/components/ui/console-button"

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

function ApplicationSetDetail() {
  const searchParams = useSearchParams();
  const namespace = searchParams.get("namespace") ?? "";
  const name = searchParams.get("name") ?? "";

  const [set, setSet] = useState<ApplicationSet | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const fetchData = useCallback(async () => {
    if (!namespace || !name) return;
    setLoading(true);
    setError(null);
    try {
      const res = await client.getApplicationSet({ namespace, name });
      setSet(res.applicationset ?? null);
    } catch (err) {
      setError("Failed to load application set");
      console.error(err);
    } finally {
      setLoading(false);
    }
  }, [namespace, name]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    fetchData();
  }, [fetchData]);

  const pageTitle = set?.name ?? name;
  const pageNamespace = set?.namespace ?? namespace;

  return (
    <div>
      <PageHead
        title={pageTitle || "Application set"}
        say={pageNamespace ? `Makes applications in ${pageNamespace}.` : undefined}
        crumbs={pageTitle ? [{ label: pageTitle }] : undefined}
        actions={
          <>
            <Link
              href={`/dashboard/release-trains/?namespace=${encodeURIComponent(pageNamespace)}&owner=${encodeURIComponent(pageTitle)}`}
              className={consoleButtonClass()}
            >
              Review in release train
            </Link>
            <ConsoleButton onClick={fetchData} disabled={loading}>
              <RefreshCw aria-hidden className={`size-3.5 ${loading ? "motion-safe:animate-spin" : ""}`} />
              Refresh
            </ConsoleButton>
          </>
        }
      />
      <PageBody>

      {error && (
        <div className="rounded-[4px] border border-destructive/20 bg-destructive/5 px-4 py-3 text-sm text-destructive">
          {error}
        </div>
      )}

      {loading && !set ? (
        <div className="space-y-4">
          <SkeletonCard />
        </div>
      ) : !set ? (
        <Card>
          <CardContent className="py-12 text-center text-muted-foreground">
            Application set not found.
          </CardContent>
        </Card>
      ) : (
        <div className="space-y-4">
          <div className="grid gap-4 md:grid-cols-2">
            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="flex items-center gap-2 text-lg">
                  <FolderTree className="h-5 w-5" />
                  Status
                </CardTitle>
              </CardHeader>
              <CardContent>
                <div className="flex items-center justify-between py-2 text-sm">
                  <span className="text-muted-foreground">Phase</span>
                  <StatusBadge status={set.phase} />
                </div>
                <div className="flex items-center justify-between py-2 text-sm">
                  <span className="text-muted-foreground">Applications generated</span>
                  <span className="font-medium">{set.applications}</span>
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="flex items-center gap-2 text-lg">
                  <Rocket className="h-5 w-5" />
                  Generated Applications
                </CardTitle>
              </CardHeader>
              <CardContent>
                <p className="text-sm text-muted-foreground">
                  {set.applications === 0
                    ? "This application set has not generated any applications yet."
                    : `${set.applications} application${set.applications === 1 ? "" : "s"} managed by this set.`}
                </p>
              </CardContent>
            </Card>
          </div>

          <ApplicationSetRollingSync applicationSet={set} />
        </div>
      )}
      </PageBody>
    </div>
  );
}

export default function ApplicationSetDetailPage() {
  return (
    <Suspense
      fallback={<PageLoading title="Application set">Reading the application set</PageLoading>}
    >
      <ApplicationSetDetail />
    </Suspense>
  );
}
