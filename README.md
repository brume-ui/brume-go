# brume-go

Go connector that serves brume-ui admin pages, the Go counterpart of brume-laravel.

Status: pre-release scaffold (batch G1). It currently holds the vendored brume-ui JSON schema
(`0.4.0`, UI `0.1.0-alpha.46`) and the contract test harness; the runtime is still to come.

## Sign-in

Set exactly one of `Config.Auth` (Brume's built-in login at `<prefix>/login`) and
`Config.CurrentUser` (your app signs admins in; guests are sent to `Config.LoginURL`, and
`Config.LogoutURL`, when set, is the sign-out link).

- **Remember me**: the login form's `remember` box is accepted and ignored for now. A sign-in
  lasts as long as the session (120 minutes idle).
- **Throttling**: 5 failed attempts per login and client IP, then 60 seconds' wait. The default
  limiter is in memory, so with several instances supply a shared one through `Config.Throttle`
  (`auth.Throttle`).
- **Client IP**: Brume uses the host of `r.RemoteAddr` and never trusts `X-Forwarded-For`. Behind
  a reverse proxy, set `RemoteAddr` from the proxy's header in your own middleware, or every
  admin shares the proxy's address (and its throttle).
