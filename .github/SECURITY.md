# Security Policy

## Reporting a vulnerability

Report vulnerabilities privately through this repository's **Security** tab,
then **Report a vulnerability**. If that option is unavailable, use a private
contact explicitly provided by the maintainer. Do not put vulnerability details
in a public issue.

Include reproduction steps and the affected version.
<!-- forge:scaffold -->
You can expect an acknowledgement within a few days.
<!-- /forge:scaffold -->

## Built-in safeguards

- `govulncheck` runs in CI and fails on reachable vulnerabilities.
- GitHub Actions are pinned to commit SHAs, and Dependabot keeps them current.
- Release checksums are signed with cosign keyless signing; archives ship an SBOM.
- Releases are uploaded as drafts and published only once every asset is in
  place. See [the release workflow](RELEASING.md).
- Public GitHub.com releases publish build provenance attestations identifying
  the workflow and source revision. See [release verification](RELEASING.md#verify-a-release).
- Bearer tokens are verified against JWKS (OIDC) or a configured public key;
  the development fallback key is never used outside the development environment.
- Production refuses to start without a token issuer, an audience, and exactly
  one verifier (`FORGE_AUTH_JWKS_URL` or `FORGE_AUTH_PUBLIC_KEY_PATH`).
- `/docs` loads its pinned Scalar script with Subresource Integrity and sends a
  Content-Security-Policy.
- `/metrics` is served without authentication on the public API port, unlike
  pprof and expvar on the admin port. Restrict it at the proxy or network.
- Logs pass through a redaction handler that scrubs known sensitive keys.
- `X-Forwarded-For` is ignored unless the connecting peer is in
  `FORGE_HTTP_TRUSTED_PROXIES`, so a client cannot spoof its address to the
  rate limiter or the access log. The `client.address` attribute on traces is
  set by otelhttp from the raw header and is not trust-filtered; rely on
  `network.peer.address` or the access log instead.

These reduce risk but do not replace your own review. Audit the auth, CORS, and
rate-limit settings before deploying.
