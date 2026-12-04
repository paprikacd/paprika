import { resolveHostPath, useHostBridge, type HostLinkProps } from "./host-bridge"

export function HostLink({ href, onClick, children, ...rest }: HostLinkProps) {
  const bridge = useHostBridge()
  const resolvedHref = resolveHostPath(href, bridge)

  if (bridge.LinkComponent) {
    const CustomLink = bridge.LinkComponent
    return (
      <CustomLink href={resolvedHref} onClick={onClick} {...rest}>
        {children}
      </CustomLink>
    )
  }

  return (
    <a
      href={resolvedHref}
      onClick={(event) => {
        onClick?.(event)
        if (!event.defaultPrevented && bridge.onNavigate) {
          event.preventDefault()
          bridge.onNavigate(resolvedHref)
          bridge.onEvent?.({
            type: "navigate",
            payload: { href: resolvedHref },
            timestamp: Date.now(),
          })
        }
      }}
      {...rest}
    >
      {children}
    </a>
  )
}
