import type { AccessGrant, GetMyAccessResponse } from "@/gen/paprika/v1/api_pb"

/** The roles, from the least to the most, and what each lets someone do. */
export const ROLES = [
  { role: "viewer", can: "See applications, their history, logs, dashboards and manifests." },
  { role: "deployer", can: "Also sync, restart, scale, run workflows, move rollouts along and roll back." },
  { role: "approver", can: "See the same as a Viewer, and approve or reject gates." },
  { role: "maintainer", can: "Everything above, and change applications, pipelines and live resources." },
  { role: "owner", can: "Everything above, and delete applications and give people roles." },
] as const

export function roleName(role: string): string {
  return role.charAt(0).toUpperCase() + role.slice(1)
}

export function whatRoleCan(role: string): string {
  if (role === "admin") return "Everything on this install, dashboards and observability providers too."
  return ROLES.find((one) => one.role === role)?.can ?? ""
}

function listed(names: readonly string[]): string {
  return names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`
}

/** Where a role counts, from the application out to the namespace. */
export function whereItCounts(grant: AccessGrant): string {
  const { applications, projects, namespaces } = grant
  if (projects.length + namespaces.length === 0) return "Everywhere"
  const within = [
    projects.length ? `${projects.length > 1 ? "projects" : "project"} ${listed(projects)}` : "every project",
    namespaces.length ? `namespace${namespaces.length > 1 ? "s" : ""} ${listed(namespaces)}` : "every namespace",
  ].join(", in ")
  const where = applications.length ? `Applications called ${listed(applications)}, in ${within}` : within
  return where.charAt(0).toUpperCase() + where.slice(1)
}

/** How things stand, in one sentence. */
export function accessSentence({ mode, grants }: GetMyAccessResponse): string {
  const count = grants.length === 1 ? "one role" : `${grants.length} roles`
  switch (mode) {
    case "enforce":
      return grants.length ? `You have ${count}. They decide what you may do.` : "You have no role yet, so there is nothing for you to see."
    case "report":
      return "Roles don't decide anything yet. This is what they would give you."
    case "off":
      return "Nobody signs in here, so everyone who can open this page may do everything."
    default:
      return "Roles are off here. The rules of this install decide what you may do."
  }
}
