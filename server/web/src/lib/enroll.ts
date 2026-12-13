/*
 * Build the device enroll command from runtime server info.
 * Addresses always come from the API or the current origin — never hardcoded.
 */

import type { ServerInfo } from '@/api/types'

/** Extract the control port from a bind like ":7000" / "0.0.0.0:7000" / "[::]:7000". */
export function controlPort(bind: string): string {
  if (!bind) return '7000'
  const colon = bind.lastIndexOf(':')
  if (colon === -1) {
    return /^\d+$/.test(bind) ? bind : '7000'
  }
  const port = bind.slice(colon + 1)
  return /^\d+$/.test(port) ? port : '7000'
}

export function enrollCommand(opts: {
  serverInfo: ServerInfo | null
  fingerprint: string
  token: string
}): string {
  const host =
    opts.serverInfo?.public_host?.trim() ||
    (typeof window !== 'undefined' ? window.location.hostname : '') ||
    'your-server'
  const port = controlPort(opts.serverInfo?.control_bind ?? '')
  return `frphk-client enroll --server ${host}:${port} --token ${opts.token} --fingerprint ${opts.fingerprint}`
}
