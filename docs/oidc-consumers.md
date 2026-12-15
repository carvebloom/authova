# Browser and server OIDC consumers

Each App has its own canonical issuer, `<Core origin>/a/<app_key>`; never configure
the Core root origin as the issuer. Register each relying party independently.
Use an exact redirect URI, authorization code, S256 PKCE, state and nonce.
Confidential clients use `client_secret_basic`; public SPA clients use `none`.

`allowed_audiences` must be URI values, for example `urn:example:api`.
Ordinary client audiences are fixed at registration; the `resource` request
parameter is reserved for Agent installation resource binding. ID Token audience
is the client ID; API access-token audience is the registered resource audience.
Access tokens use RS256 and `typ=at+jwt`; ID Tokens are not API credentials.
Discover the exact issuer's JWKS and validate signature, issuer, audience and time
claims, and nonce/state for login. Do not infer privileges from email or silently
merge identities: persist an exact `(issuer, subject)` identity and explicitly
assign local application permissions. No groups or system-admin claims are
implicitly exposed to consumers.

## Team sign-in across projects

For example, register the issue tracker and the documentation site as two
different clients under the same organization App. Admit the member to both
clients. Each site keeps its own callback, client ID and local permissions.
Send the browser to the normal authorization endpoint with S256 PKCE,
`scope=openid profile`, a fresh state and nonce. No extra API or shared RP
cookie is required. Never forward an Authova cookie to another site.

For up to ten minutes after a password login, the second site can offer the
recent account on Authova's hosted page. The user must confirm the destination
and scopes. The server checks both admissions again on confirmation, then issues
an independent session with the original authentication time. Signing in at
the second site changes the current browser session. An older tab must start
again if its session or admission versions changed.

This shortcut is limited to ordinary members with a display name. It is not
offered across Apps, for MFA-protected accounts, administrators, Agents,
offline access, explicit prompts, max_age, account hints or requested ACRs.
Use `prompt=login` to require an interactive login. Silent authorization
(`prompt=none`) still returns `login_required`. Logging out of one RP does
not terminate the other site's local session.

## SPA CORS

On discovery, JWKS, token, revocation and UserInfo endpoints, a cross-origin
browser request is admitted only when its exact `Origin` matches the origin of a
redirect registered to an **active public client in that App**. Confidential,
system and disabled clients do not grant browser CORS. Scheme, hostname and port
must match. A registration in another App grants nothing. Cookie-authenticated
login/consent/authorization pages are outside this CORS API surface.

Preflight accepts only the endpoint's methods and `Content-Type`, `Authorization`
and `Accept` headers. Replies vary by Origin/preflight fields and return the exact
allowed origin, never a wildcard or `Access-Control-Allow-Credentials`. Provider
library CORS headers are filtered so the library cannot broaden this policy.
Originless server-to-server traffic and same-Core-origin traffic retain normal
endpoint validation. Database lookup failures fail closed. OAuth client auth,
PKCE, signature and audience checks remain in force; CORS is not authentication.

## Refresh and logout

For rotating refresh tokens, register the `refresh_token` grant and request
`offline_access`. Use the discovered revocation endpoint to revoke this RP's
refresh token. Revocation/reuse semantics are checked by the provider. An API
performing only offline JWT validation cannot observe immediate revocation before
expiry; deploy introspection or another explicit state check if that is required.

There is currently no advertised RP-initiated `end_session_endpoint` or dynamic
post-logout URI registration. RP local logout and token revocation do not imply
cross-application/global logout. Preserve independent local administrator and
recovery access.

## Verification

`go test -race ./internal/protocol` covers exact origins, App-bound reads,
confidential/disabled/foreign origins, methods/headers, UserInfo and fail-closed
outages. Real HTTPS integration exercised discovery, JWKS/preflight, code/PKCE,
mail OTP registration over STARTTLS, stable subjects, separated token audiences,
refresh rotation/revocation, and cross-App CORS rejection. Consumer-side signature,
state/nonce/issuer/audience and permission tests belong to each RP. A browser that
does not trust the deployment CA must fail; neither verification bypasses nor
automatic system trust changes are part of this integration.

## Go BFF

Use `github.com/carvebloom/authova/sdk/login` in a confidential server app.
Create one long-lived client at startup. Pass the exact issuer from Console, the
client ID, the secret from private storage and the registered HTTPS callback.
For a team project set the expected organization ID explicitly.

```go
rp, err := login.New(ctx, login.Config{
    Issuer: issuer, ClientID: clientID, ClientSecret: secret,
    RedirectURI: callbackURL, OrganizationID: teamID,
})
if err != nil { return err }

mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
    location, binding, err := rp.Begin()
    if err != nil { http.Error(w, "Try later", 503); return }
    http.SetCookie(w, binding)
    http.Redirect(w, r, location, http.StatusFound)
})
mux.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Cache-Control", "no-store")
    w.Header().Set("Referrer-Policy", "no-referrer")
    id, err := rp.Finish(r.Context(), r)
    if err != nil { http.Error(w, "Sign in again", 401); return }
    http.SetCookie(w, &http.Cookie{Name: login.CookieName, Path: "/",
        Secure: true, HttpOnly: true, MaxAge: -1})
    // Application hook: require a permitted local identity, rotate the
    // session ID, and expire the session no later than id.ExpiresAt.
    startLocalSession(w, r, id)
})
```

The helper requests only `openid`, uses S256 and client_secret_basic, and
checks the signed ID token and access-token hash. It returns identity fields
without exposing tokens to the browser. Bind local permissions to
`(id.Issuer, id.Subject)`. Disable callback query logging. Set a bounded local
session lifetime and handle logout independently.

Use one RP per browser host with this helper. Its host-only cookie tracks the
latest login on that host. The 1,024 pending bindings live in process memory
for up to ten minutes. A restart or a callback routed to another replica
requires a new login. Use sticky routing or your own shared OIDC transaction
store for multiple instances. For a public SPA use a public OIDC client
instead. Never bundle a confidential client secret into frontend code.
