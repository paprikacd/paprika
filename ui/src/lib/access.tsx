"use client"

import { ConnectError } from "@connectrpc/connect"
import { useQuery } from "@tanstack/react-query"
import { createContext, useContext, type ReactNode } from "react"

import { AccessRefusal, type GetMyAccessResponse } from "@/gen/paprika/v1/api_pb"
import { applicationClient } from "@/lib/use-application-data"

/** The permissions a control asks about. The server's own list is longer. */
export type Permission =
  | "applications.sync"
  | "applications.restart"
  | "applications.patch"
  | "applications.edit"
  | "gates.approve"
  | "releases.rollback"

/**
 * Why the caller may not use `permission`, or undefined when they may. Only
 * roles that decide can turn a control off here. Under any other mode, and
 * when the answer did not load, the control stays and the server decides.
 */
export function refusalOf(access: GetMyAccessResponse | undefined, permission: Permission): string | undefined {
  if (access?.mode !== "enforce") return undefined
  const asked = access.permissions.find((one) => one.permission === permission)
  return asked && !asked.allowed ? asked.reason : undefined
}

/** What a refusal by roles says, or undefined for any other error. */
export function refusalIn(error: unknown): string | undefined {
  return error instanceof ConnectError && error.findDetails(AccessRefusal).length > 0 ? error.rawMessage : undefined
}

/** Everything the caller was given. The answer is undefined until it loads. */
export function useMyAccess() {
  return useQuery({
    queryKey: ["console", "my-access"],
    queryFn: ({ signal }) => applicationClient.getMyAccess({}, { signal }),
    retry: false,
  })
}

/** Whether roles decide and the caller has none, so there is nothing to show. */
export function hasNoRole(access: GetMyAccessResponse | undefined): boolean {
  return access?.mode === "enforce" && access.grants.length === 0
}

const Access = createContext<GetMyAccessResponse | undefined>(undefined)

/** Gives the controls inside it what the caller may do on one application. */
export function ApplicationAccessProvider({ namespace, name, children }: { namespace: string; name: string; children: ReactNode }) {
  const { data } = useQuery({
    queryKey: ["console", "my-access", namespace, name],
    queryFn: ({ signal }) => applicationClient.getMyAccess({ namespace, application: name }, { signal }),
    enabled: Boolean(namespace && name),
    // An older server has no answer, and then every control stays as it was.
    retry: false,
  })
  return <Access value={data}>{children}</Access>
}

/** Why the caller may not use `permission` here, or undefined when they may. */
export function useRefusal(permission: Permission): string | undefined {
  return refusalOf(useContext(Access), permission)
}
