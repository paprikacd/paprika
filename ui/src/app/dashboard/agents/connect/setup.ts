import type { AgentSurface } from "../agent-access"

export const AGENTS = ["Claude Code", "Codex", "Cursor", "VS Code", "ChatGPT", "Another agent"] as const

export type Agent = (typeof AGENTS)[number]

export interface Setup {
  title: string
  say: string
  /** A link that opens the agent with the connection filled in. */
  install?: { label: string; href: string }
  /** What to copy: commands for a terminal, a configuration, or the address alone. */
  text: string
  copy: string
}

/** Cursor's install link: https://cursor.com/docs/mcp/install-links */
function cursorLink(name: string, address: string): string {
  const query = new URLSearchParams({ name, config: btoa(JSON.stringify({ url: address })) })
  return `cursor://anysphere.cursor-deeplink/mcp/install?${query}`
}

/**
 * VS Code's own scheme: https://code.visualstudio.com/api/extension-guides/ai/mcp
 * It also has a web address that forwards to this, which would tell that site
 * where the console is.
 */
function vsCodeLink(name: string, address: string): string {
  return `vscode:mcp/install?${encodeURIComponent(JSON.stringify({ name, type: "http", url: address }))}`
}

/**
 * How to connect one agent to one endpoint of the console the reader is on.
 * The commands are those of docs/guides/mcp-client-setup.md and
 * docs/guides/mcp-plugin.md; change them there too.
 */
export function setupFor(agent: Agent, surface: AgentSurface["label"], consoleURL: string): Setup {
  const signals = surface === "Observe"
  const address = `${consoleURL}${signals ? "/observe/mcp" : "/mcp"}`
  const name = signals ? "paprika_observe" : "paprika"
  const terminal = {
    title: "Run this",
    say: `In a terminal, on the computer where you use ${agent}.`,
    copy: "Copy the commands",
  }
  switch (agent) {
    case "Claude Code":
      return {
        ...terminal,
        text: `claude mcp add --scope user --transport http ${name} ${address}\nclaude mcp login ${name}`,
      }
    case "Codex":
      return {
        ...terminal,
        text: `codex mcp add ${name} --url ${address}\ncodex mcp login ${name}${signals ? " --scopes paprika:observe" : ""}`,
      }
    case "Cursor":
      return {
        title: "Add it",
        say: "Cursor opens with the connection filled in. Install it there, then sign in when it asks.",
        install: { label: "Add to Cursor", href: cursorLink(name, address) },
        text: JSON.stringify({ mcpServers: { [name]: { url: address } } }, null, 2),
        copy: "Copy for mcp.json",
      }
    case "VS Code":
      return {
        title: "Add it",
        say: "VS Code opens with the connection filled in. Install it there, then sign in when it asks.",
        install: { label: "Add to VS Code", href: vsCodeLink(name, address) },
        text: JSON.stringify({ servers: { [name]: { type: "http", url: address } } }, null, 2),
        copy: "Copy for mcp.json",
      }
    case "ChatGPT":
      return {
        title: "Add this address",
        say: "In ChatGPT, add a custom MCP app with this address, then sign in. It has to be an https address that ChatGPT can reach.",
        text: address,
        copy: "Copy the address",
      }
    case "Another agent":
      return {
        title: "Add this address",
        say: "Add it as a remote HTTP server, then use the agent’s own sign-in. Never paste a token.",
        text: address,
        copy: "Copy the address",
      }
  }
}

export const FIRST_ASK: Record<AgentSurface["label"], string> = {
  Fleet: "Use Paprika to show fleet status and applications that need attention.",
  Observe: "Use Paprika Observe to list my providers.",
}

export const PROBLEMS = [
  {
    title: "It says sign-in failed, or 401",
    say: "Connect again with exactly the address above. If it keeps happening, ask whoever runs this console to check its public address.",
  },
  {
    title: "It is connected, but has no tools",
    say: "Start a new chat, and check that the connection is switched on in the agent.",
  },
  {
    title: "It finds no applications",
    say: "Check which account you signed in with, and that it can see at least one project.",
  },
  {
    title: "It may look, but not change",
    say: "Connect it again and allow changes when Paprika asks. You need the right to change things yourself too.",
  },
] as const
