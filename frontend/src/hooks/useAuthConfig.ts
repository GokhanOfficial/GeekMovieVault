import { useEffect, useState } from 'react'
import { authConfig, type AuthConfig } from '../api/kratos'

/** The public sign-in addresses, or null until they are known. */
export function useAuthConfig(): AuthConfig | null {
  const [config, setConfig] = useState<AuthConfig | null>(null)
  useEffect(() => {
    let current = true
    authConfig().then(
      (loaded) => current && setConfig(loaded),
      () => undefined,
    )
    return () => {
      current = false
    }
  }, [])
  return config
}
