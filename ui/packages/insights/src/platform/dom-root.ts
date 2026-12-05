/**
 * The document or shadow root that `node` lives in, or its document when it is detached. The embed renders inside a
 * shadow root, where document-level lookups see only the shadow host: queries and focus checks start from here instead.
 */
export function rootOf(node: Node): Document | ShadowRoot {
  const root = node.getRootNode()
  if ((typeof ShadowRoot !== "undefined" && root instanceof ShadowRoot) || root.nodeType === Node.DOCUMENT_NODE) return root as Document | ShadowRoot
  return node.ownerDocument ?? document
}

/**
 * The focused element as `node`'s root sees it: inside a shadow root, the focused element in that root (null when focus
 * is outside it); in a document, the document's active element.
 */
export function activeElementFrom(node: Node): Element | null {
  return rootOf(node).activeElement
}

/**
 * Whether a closing dialog should hand focus back to its opener: focus is still inside `element`, or it went with it.
 * Lost focus shows as the document's body, or, inside a shadow root, as nothing focused in that root while the
 * document's focus rests on the shadow host. Focus the user moved elsewhere, in the host page or in the root, stays.
 */
export function focusLeftWith(element: Element): boolean {
  const root = rootOf(element)
  const active = root.activeElement
  if (active && element.contains(active)) return true
  const documentActive = element.ownerDocument.activeElement
  if (documentActive === null || documentActive === element.ownerDocument.body) return true
  return typeof ShadowRoot !== "undefined" && root instanceof ShadowRoot && active === null && documentActive === root.host
}
