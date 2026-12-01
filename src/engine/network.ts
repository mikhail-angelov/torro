import { lookup } from 'node:dns/promises'
import { isIP } from 'node:net'
import ipaddr from 'ipaddr.js'

const maxRedirects = 5
const maxTrackerBytes = 1024 * 1024
const httpProtocols = new Set(['http:', 'https:'])
const withoutBrackets = (host: string) => host.replace(/^\[|\]$/g, '')
const urlHost = (address: string) => isIP(address) === 6 ? '[' + address + ']' : address

export function isAllowedAddress(address: string | undefined, allowLoopback = false): boolean {
  if (!address || !isIP(address)) return false
  const ip = ipaddr.process(address)
  const range = ip.range()
  if (allowLoopback && range === 'loopback') return true
  return range === 'unicast' && (ip.kind() === 'ipv4' || ipaddr.IPv6.parse(address).match(ipaddr.IPv6.parse('2000::'), 3))
}

async function boundedResponse(response: Response) {
  if (!response.body) return response
  const reader = response.body.getReader()
  const chunks: Uint8Array[] = []
  let length = 0
  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      length += value.length
      if (length > maxTrackerBytes) throw new Error('The tracker response is too large.')
      chunks.push(value)
    }
  } catch (error) {
    await reader.cancel().catch(() => {})
    throw error
  } finally {
    reader.releaseLock()
  }
  const bytes = new Uint8Array(length)
  let offset = 0
  for (const chunk of chunks) {
    bytes.set(chunk, offset)
    offset += chunk.length
  }
  return new Response(bytes, { status: response.status, headers: response.headers })
}

export function torrentNetwork(allowLoopback = false) {
  const allowAddress = (address: string | undefined) => isAllowedAddress(address, allowLoopback)

  async function resolveAddresses(hostname: string, family?: 4 | 6) {
    const host = withoutBrackets(hostname)
    const addresses = isIP(host)
      ? [{ address: host, family: isIP(host) }]
      : await lookup(host, { all: true, family })
    const allowed = addresses.filter(candidate =>
      (!family || candidate.family === family) && allowAddress(candidate.address))
    if (allowed.length === 0) throw new Error('The tracker address is outside the public Internet.')
    return allowed.map(candidate => candidate.address)
  }

  async function resolveTrackerHost(host: string, family: 4 | 6) {
    return (await resolveAddresses(host, family))[0]
  }

  async function fetchTracker(url: string, options: Pick<RequestInit, 'headers' | 'signal'>) {
    let target = new URL(url)
    for (let hop = 0; hop <= maxRedirects; hop++) {
      if (!httpProtocols.has(target.protocol) || target.username || target.password) {
        throw new Error('The tracker URL must use HTTP or HTTPS without credentials.')
      }
      options.signal?.throwIfAborted()
      const headers = new Headers(options.headers)
      headers.set('Host', target.host)
      const serverName = withoutBrackets(target.hostname)
      const addresses = await resolveAddresses(serverName)
      let response: Response | undefined
      let failure: unknown
      for (const address of addresses) {
        const endpoint = new URL(target)
        // Dial only the validated address. Host and TLS keep the original origin.
        endpoint.hostname = urlHost(address)
        try {
          response = await fetch(endpoint, {
            signal: options.signal, headers, proxy: false, redirect: 'manual', keepalive: false,
            tls: { serverName },
          })
          break
        } catch (error) {
          options.signal?.throwIfAborted()
          failure = error
        }
      }
      if (!response) throw failure ?? new Error('Could not connect to the tracker.')
      if (![301, 302, 303, 307, 308].includes(response.status)) return boundedResponse(response)
      const location = response.headers.get('Location')
      await response.body?.cancel()
      if (!location || hop === maxRedirects) throw new Error('Invalid tracker redirect.')
      const next = new URL(location, target)
      if (target.protocol === 'https:' && next.protocol !== 'https:') {
        throw new Error('An HTTPS tracker redirected to an insecure URL.')
      }
      target = next
    }
    throw new Error('Too many tracker redirects.')
  }

  return { allowAddress, resolveTrackerHost, fetchTracker }
}
