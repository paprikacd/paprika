"use client"

import { useQuery } from "@tanstack/react-query"
import { createContext, useContext, type ReactNode } from "react"

import type { GetMyAccessResponse } from "@/gen/paprika/v1/api_pb"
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
