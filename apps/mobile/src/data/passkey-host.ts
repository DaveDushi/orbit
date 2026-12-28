/**
 * Where the app can use passkeys. iOS gives the app passkeys only for the domains in its `webcredentials:` associated
 * domains (app.json `ios.associatedDomains`), each of which serves the app's association file to Apple. The server
 * makes the app host's passkeys there (ORBIT_PUBLIC_APP_URL), so only a server at one of those hosts offers them.
 */

/** The hosts of the `webcredentials:` entries. */
export function passkeyHosts(associatedDomains: readonly string[] | undefined): string[] {
  return (associatedDomains ?? []).flatMap((entry) => {
    const host = entry.match(/^webcredentials:([^?]+)/)?.[1]
    return host ? [host.toLowerCase()] : []
  })
}

/** `https://Orbit-App.example.com:443/x` → `orbit-app.example.com`. */
export function hostOf(server: string): string {
  return (
    server
      .trim()
      .replace(/^https?:\/\//i, '')
      .split(/[/:?#]/)[0] ?? ''
  ).toLowerCase()
}

export function passkeysWorkOn(server: string, associatedDomains: readonly string[] | undefined): boolean {
  const host = hostOf(server)
  return host !== '' && passkeyHosts(associatedDomains).includes(host)
}

/** The person closed the passkey sheet: not an error worth showing. */
export function isPasskeyCancel(error: unknown): boolean {
  if (!(error instanceof Error)) return false
  const code = (error as Error & { code?: unknown }).code
  return (typeof code === 'string' && /cancel/i.test(code)) || /cancel/i.test(error.message)
}

/** The `publicKey` part of the server's `{ publicKey: … }` options. */
export function publicKeyOf<T>(options: { [key: string]: unknown }): T {
  const publicKey = options.publicKey
  if (!publicKey || typeof publicKey !== 'object') throw new Error('The passkey options from the server are invalid.')
  return publicKey as T
}
