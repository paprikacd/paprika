import type { AccessGrant, GetMyAccessResponse } from "@/gen/paprika/v1/api_pb"

/** The roles, from the least to the most, and what each lets someone do. */
export const ROLES = [
  { role: "viewer", can: "See applications, their history, logs, dashboards and manifests." },
  { role: "deployer", can: "See everything, sync, restart, scale, run workflows, move rollouts along and roll back." },
  { role: "approver", can: "See everything, and approve or reject gates." },
  { role: "maintainer", can: "Do what a Deployer and an Approver may, and change applications, pipelines and live resources." },
  { role: "owner", can: "Do what a Maintainer may, and delete applications and give people roles." },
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
      return grants.length
        ? `You have ${count}. ${grants.length === 1 ? "It decides" : "They decide"} what you may do.`
        : "Roles decide what people may see and do here."
    case "report":
      return "Roles don't decide anything yet. This is what they would give you."
    case "off":
      return "Nobody signs in here, so everyone who can open this page may do everything."
    default:
      return "Roles are off here. The rules of this install decide what you may do."
  }
}
