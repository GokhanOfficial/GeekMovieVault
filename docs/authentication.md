# Sign-in with Ory Kratos

[Ory Kratos](https://www.ory.sh/kratos/) is the only identity and session system. The app has no password database,
no session cookie and no redirect-based login of its own:

- The `/login` page talks to the Kratos browser API directly and never leaves the app. Passkey is the default tab,
  password the second; a TOTP or recovery code is asked for when the account has a second factor.
- For every protected request the Go API sends the visitor's cookies to `KRATOS_INTERNAL_URL/sessions/whoami` and
  accepts only an `active` session. Answers are kept in memory for 20 seconds under the SHA-256 hash of the cookie, and
  dropped at once on sign-out.
- Signing out ends the Kratos session. With a central Kratos that signs the browser out of every app that uses it.
- Links that work without a browser session (signed HLS, playback, subtitle and add-on tokens) are signed with
  `JWT_SECRET` and do not involve Kratos.

## Settings

| Variable | Default | Meaning |
|---|---|---|
| `KRATOS_PUBLIC_URL` | `/_auth` | Where the browser reaches Kratos: a path on this origin (bundled) or `https://id.example.com` (central) |
| `KRATOS_INTERNAL_URL` | `http://kratos:4433` | Where the API reaches the Kratos **public** API |
| `PORTAL_SETTINGS_URL` | empty | Account portal linked from the user menu, e.g. `https://auth.example.com/settings`. Empty: passkeys, password and second factor are managed on the app's settings page |
| `ADMIN_ROLE_NAME` | `admin` | `metadata_public.role` value that makes an identity an administrator |
| `ADMIN_EMAILS` | empty | Optional comma-separated fallback list. Only addresses Kratos reports as **verified** count |

`COMPOSE_PROFILES` and `APP_PUBLIC_URL` in `.env.example` are not read by the app; they only configure the bundled
Kratos container.

## Bundled Kratos (`standalone` profile)

`COMPOSE_PROFILES=standalone` starts `oryd/kratos:v1.3.1` with SQLite in the `kratos_data` volume. Set
`APP_PUBLIC_URL` to the address people open. The container creates its secrets on first start and publishes no port.
Nginx forwards only the sign-in, sign-out and settings flows under `/_auth/`; the admin API listens on `127.0.0.1`
inside the container.

- Kratos cookies are `Secure`. `http://localhost` works in Chrome and Firefox; every other address needs HTTPS.
- Passkeys are bound to the host name in `APP_PUBLIC_URL` and stop working when it changes.
- There is no public registration and no email delivery: the operator creates accounts and resets passwords.

Create the first administrator:

```bash
docker exec -i geekmovievault-kratos kratos import identities -e http://127.0.0.1:4434 <<'JSON'
{"schema_id":"default","traits":{"email":"admin@example.com","username":"admin"},"metadata_public":{"role":"admin"},"credentials":{"password":{"config":{"password":"CHANGE-ME"}}},"verifiable_addresses":[{"value":"admin@example.com","verified":true,"via":"email","status":"completed"}]}
JSON
```

For an ordinary user run the same command without `"metadata_public":{"role":"admin"},`. Further operations go through
the same CLI:

```bash
docker exec geekmovievault-kratos kratos list identities -e http://127.0.0.1:4434
docker exec geekmovievault-kratos kratos delete identity <id> -e http://127.0.0.1:4434
```

Back up the `kratos_data` volume together with `./data`; it holds the accounts and the secrets.

## Central Kratos

Leave `COMPOSE_PROFILES` empty and set the addresses:

```env
COMPOSE_PROFILES=
KRATOS_PUBLIC_URL=https://id.example.com
KRATOS_INTERNAL_URL=http://ory-kratos:4433
```

The `app` container must be able to reach `KRATOS_INTERNAL_URL`. If Kratos runs in another Docker network, join it in
the untracked `docker-compose.override.yml`:

```yaml
services:
  app:
    networks:
      - default
      - identity

networks:
  identity:
    external: true
```

The central Kratos has to know the app's origin, here `https://movies.example.com`:

```yaml
serve:
  public:
    cors:
      enabled: true
      allow_credentials: true
      allowed_origins: [https://movies.example.com]
      allowed_headers: [Content-Type, Accept]
      allowed_methods: [GET, POST]
cookies:
  domain: example.com        # must cover both host names
session:
  whoami:
    required_aal: highest_available
selfservice:
  allowed_return_urls: [https://movies.example.com]
  methods:
    passkey:
      config:
        rp:
          id: example.com
          origins: [https://id.example.com, https://movies.example.com]
```

Browser and app must share a parent domain, because Kratos sessions are cookies. The frontend container adds exactly
the origin of `KRATOS_PUBLIC_URL` to `connect-src` of the Content-Security-Policy.

## Accounts, approval and administrators

A new identity gets a local account that waits for approval (`approved = 0`) under `/admin/users`. Administrators are
approved automatically when they become one. Access to `/admin` fails closed: without the role or a verified address on
the list the answer is no, and every change made with a session cookie is refused unless it comes from the app's own
origin or one in `CORS_ORIGINS`.

## Upgrading from the OIDC version

Migration `027` moves the existing accounts, with their approval, to `kratos_identities` and drops `oidc_accounts`.
Local user ids do not change, so watch history, lists and preferences stay in place. On the first Kratos sign-in each
account is claimed once, in one transaction:

1. by `metadata_public.legacy_casdoor_id`, which must equal the former OIDC `sub`, or
2. by a verified email (case-insensitive), as long as it identifies exactly one unclaimed account.

Anything else becomes a new account that waits for approval.

1. **Back up `./data` first.** The migration cannot be undone by starting an older image.
2. Create the identities in Kratos with their verified email and, if known, `metadata_public.legacy_casdoor_id`.
3. Add the variables above to `.env` and remove `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`,
   `OIDC_REDIRECT_URI`, `ADMIN_SUBS`, `JWT_EXPIRY_DAYS`, `RATE_LIMIT_LOGIN_PER_MINUTE` and
   `AUTH_USER_CACHE_TTL_SECONDS`. Keep `JWT_SECRET`.
4. Start the new version. Everybody signs in again.
