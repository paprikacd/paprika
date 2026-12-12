export const runtimes = [
  {id: "sandbox", name: "Sandbox"},
  {id: "kubernetes", name: "Kubernetes"},
  {id: "instance", name: "Instance"},
  {id: "", name: "Unassigned"},
] as const

export const hostedSandboxProviders = ["agent37", "sail", "boat"] as const

const providers = new Map([
  ["agent37", "Agent37"], ["sail", "Sail"], ["boat", "Boat"], ["kind", "Kind"],
  ["local", "Local"], ["vultr", "Vultr"], ["aws", "AWS"], ["azure", "Azure"], ["gce", "Google Cloud"],
])
const agents = new Map([
  ["micropod", "Micropod"], ["kubelet", "kubelet"], ["paprika-bridge", "Paprika bridge"],
])

export const runtimeName = (runtime: string) => runtimes.find(item => item.id === runtime)?.name ?? runtime
export const providerName = (provider: string) => providers.get(provider) ?? (provider || "Provider unreported")
export const agentName = (agent: string) => agents.get(agent) ?? agent
