/** Kratos passkey nodes <-> navigator.credentials (same wire format as Ory's webauthn.js). */

const decode = (value: string): Uint8Array<ArrayBuffer> =>
  Uint8Array.from(atob(value.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0))

function encode(value: ArrayBuffer | null): string {
  let binary = ''
  for (const byte of new Uint8Array(value ?? new ArrayBuffer(0))) binary += String.fromCharCode(byte)
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

type JsonDescriptor = { id: string; type: 'public-key'; transports?: AuthenticatorTransport[] }
const descriptors = (list?: JsonDescriptor[]) => list?.map((c) => ({ ...c, id: decode(c.id) }))

export const passkeySupported = (): boolean => typeof window.PublicKeyCredential === 'function' && !!navigator.credentials

/** Thrown away by the browser prompt (cancel, timeout) rather than a real failure. */
export const isPasskeyCancelled = (e: unknown): boolean =>
  ['NotAllowedError', 'AbortError'].includes((e as { name?: string } | null)?.name ?? '')

/** @param challenge value of the `passkey_challenge` node @returns value for `passkey_login` */
export async function getPasskey(challenge: string): Promise<string> {
  const { publicKey } = JSON.parse(challenge) as { publicKey: Omit<PublicKeyCredentialRequestOptions, 'challenge' | 'allowCredentials'> & { challenge: string; allowCredentials?: JsonDescriptor[] } }
  const credential = (await navigator.credentials.get({
    publicKey: { ...publicKey, challenge: decode(publicKey.challenge), allowCredentials: descriptors(publicKey.allowCredentials) },
  })) as PublicKeyCredential | null
  if (!credential) throw new DOMException('No credential', 'NotAllowedError')
  const response = credential.response as AuthenticatorAssertionResponse
  return JSON.stringify({
    id: credential.id,
    rawId: encode(credential.rawId),
    type: credential.type,
    response: {
      authenticatorData: encode(response.authenticatorData),
      clientDataJSON: encode(response.clientDataJSON),
      signature: encode(response.signature),
      userHandle: encode(response.userHandle),
    },
  })
}

/** @param options value of the `passkey_create_data` node @returns value for `passkey_settings_register` */
export async function createPasskey(options: string): Promise<string> {
  const { publicKey } = JSON.parse(options) as {
    publicKey: Omit<PublicKeyCredentialCreationOptions, 'challenge' | 'user' | 'excludeCredentials'> & {
      challenge: string
      user: { id: string; name: string; displayName: string }
      excludeCredentials?: JsonDescriptor[]
    }
  }
  const credential = (await navigator.credentials.create({
    publicKey: {
      ...publicKey,
      challenge: decode(publicKey.challenge),
      user: { ...publicKey.user, id: decode(publicKey.user.id) },
      excludeCredentials: descriptors(publicKey.excludeCredentials),
    },
  })) as PublicKeyCredential | null
  if (!credential) throw new DOMException('No credential', 'NotAllowedError')
  const response = credential.response as AuthenticatorAttestationResponse
  return JSON.stringify({
    id: credential.id,
    rawId: encode(credential.rawId),
    type: credential.type,
    response: { attestationObject: encode(response.attestationObject), clientDataJSON: encode(response.clientDataJSON) },
  })
}
