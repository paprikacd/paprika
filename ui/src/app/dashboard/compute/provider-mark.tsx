import { hostedSandboxProviders } from "./compute-model"

export function ProviderMark({ provider }: { provider: string }) {
  if (!hostedSandboxProviders.some(id => id === provider)) return null
  // eslint-disable-next-line @next/next/no-img-element -- Small bundled provider marks, no external request.
  return <img src={`${process.env.NEXT_PUBLIC_BASE_PATH ?? ""}/brands/${provider}.png`} alt="" width={18} height={18} className="shrink-0 rounded-[4px] bg-card" />
}
