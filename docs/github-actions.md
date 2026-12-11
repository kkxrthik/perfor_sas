# GitHub Actions CI integration

PerTaaS accepts a short lived, revocable bearer token for CI. API tokens are shown only in the create response and stored as a SHA-256 hash. Use HTTPS for all calls.

## Create a CI token

Sign in to PerTaaS and create a token with the minimum scopes required. The JWT session is used only to manage tokens; the resulting token can run tests and read its own test status/results.

```sh
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer $PERTAAS_SESSION_JWT" \
  -H 'Content-Type: application/json' \
  -d '{"name":"GitHub Actions","scopes":["tests:run","tests:read"],"expires_in_days":90}' \
  https://pertaas.example.com/api/auth/tokens
```

Copy the top-level `token` value from the response immediately; it cannot be retrieved later. Add it in the repository's **Settings → Secrets and variables → Actions** as `PERTAAS_API_TOKEN`. Add the service root (for example `https://pertaas.example.com`) as the `PERTAAS_API_URL` repository variable. Rotate by creating a replacement token, updating the GitHub secret, then revoking the old token with `DELETE /api/auth/tokens/{id}`. `GET /api/auth/tokens` lists metadata only.

Each user may have up to 10 active API tokens. Tokens expire after at most 365 days. PerTaaS also enforces account test concurrency, payload, virtual-user, timeout, and duration limits. Test submission validates the same configuration rules as the web application; ownership checks apply to referenced endpoints and jobs.

## Add the workflow

Copy [the example workflow](examples/github-actions/pertaas.yml) into `.github/workflows/pertaas.yml` in the consuming repository, and copy [the CI helper](examples/github-actions/pertaas-ci.mjs) into `.github/scripts/pertaas-ci.mjs`. The workflow checks out the repository and invokes the Node.js helper; it needs no third party CLI, curl, or jq installation. Run **PerTaaS performance test** from the Actions tab and provide the target URL, virtual users, and duration. Edit the threshold object in the helper to match your service's SLOs.

The helper submits `POST /api/tests` and retains the returned `job.id` in the GitHub Actions output. It polls `GET /api/tests/{id}` every 10 seconds for up to 15 minutes by default (change `PERTAAS_POLL_INTERVAL_SECONDS` and `PERTAAS_MAX_WAIT_SECONDS` in the workflow to configure), then fetches `GET /api/tests/{id}/results`. It fails on API/validation/quota errors, execution failure, timeout, or a failed persisted threshold evaluation, and prints threshold failure details when present. Successful runs print a result summary. API request timeouts default to 30 seconds and can be changed with `PERTAAS_REQUEST_TIMEOUT_MS`. Increase the workflow's `timeout-minutes` too if you raise the maximum wait.

API token scopes are enforced on every request: `tests:run` allows submit/stop and `tests:read` allows status/results. Token creation and revocation require a normal authenticated user session. The workflow gives `GITHUB_TOKEN` read access to repository contents only, disables persisted checkout credentials, and exposes the CI secret only to the test step. The helper sends the token in an HTTPS authorization header and does not log it or place it in process arguments, URLs, output files, or workflow YAML. GitHub masks secret values supplied through `secrets`.

## API response behavior

- `POST /api/tests` returns `201` and `{ "job": { "id": "…", "status": "QUEUED" } }`.
- `GET /api/tests/{id}` returns the owned job state and a useful `error_message` on execution failure.
- `GET /api/tests/{id}/results` returns `execution_succeeded`, `thresholds_passed`, metrics, and threshold evaluation.
- Invalid JSON/configuration returns `400`; missing/invalid credentials return `401`; insufficient scope or foreign resources return `403`; unknown IDs return `404`; quota exhaustion returns `429`; unavailable services return `503`.

## Local mocked request smoke test

Run the helper's local automated tests from the repository root with `node --test docs/examples/github-actions/pertaas-ci.test.mjs`. To submit a live smoke test, set `PERTAAS_API_URL`, `PERTAAS_API_TOKEN`, `TARGET_URL`, `VUS`, and `DURATION`, then invoke `node docs/examples/github-actions/pertaas-ci.mjs`:

```sh
export PERTAAS_API_URL=https://pertaas.example.com
export PERTAAS_API_TOKEN="$YOUR_CI_TOKEN"
export TARGET_URL=https://test.k6.io
export VUS=1
export DURATION=5
node docs/examples/github-actions/pertaas-ci.mjs
```

Keep the token in a secure environment variable or secret manager; do not paste a real token into shell history. The helper reports authentication, scope, validation, quota, service, and timeout errors without printing the bearer token. A hosted GitHub Actions run requires a reachable PerTaaS deployment and the repository secret/variable setup above.

For troubleshooting, verify the API root has no `/api` suffix, the token is active and has both `tests:run` and `tests:read`, and the test target meets the account's URL and resource limits. HTTP `401` means missing, expired, or revoked credentials; `403` usually means a missing scope or job ownership mismatch; `429` means a token or active-job quota was reached. Increase the maximum wait only when the account permits longer tests; polling never runs indefinitely.
