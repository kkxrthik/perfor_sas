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

Copy `.api_token.token` from the response immediately; it cannot be retrieved later. Add it in the repository's **Settings → Secrets and variables → Actions** as `PERTAAS_API_TOKEN`. Add the service root (for example `https://pertaas.example.com`) as the `PERTAAS_API_URL` repository variable. Rotate by creating a replacement token, updating the GitHub secret, then revoking the old token with `DELETE /api/auth/tokens/{id}`. `GET /api/auth/tokens` lists metadata only.

Each user may have up to 10 active API tokens. Tokens expire after at most 365 days. PerTaaS also enforces account test concurrency, payload, virtual-user, timeout, and duration limits. Test submission validates the same configuration rules as the web application; ownership checks apply to referenced endpoints and jobs.

## Add the workflow

Copy [the example workflow](examples/github-actions/pertaas.yml) into `.github/workflows/pertaas.yml` in the consuming repository. Run **PerTaaS performance test** from the Actions tab and provide the target URL, virtual users, and duration. Edit the threshold object in the workflow to match your service's SLOs.

The workflow submits `POST /api/tests` with inline JSON and reads the returned `job.id`. It polls `GET /api/tests/{id}` every 10 seconds for up to 15 minutes, then fetches `GET /api/tests/{id}/results`. It fails on API/validation/quota errors, execution failure, timeout, or `thresholds_passed: false`, and prints threshold failure details when present. Successful runs print a sanitized result summary.

API token scopes are enforced on every request: `tests:run` allows submit/stop and `tests:read` allows status/results. Token creation and revocation require a normal authenticated user session. The API logs request paths and status only; never enable curl verbose/trace flags in CI, and never put tokens in URLs, command arguments, or workflow YAML. GitHub masks secret values supplied through `secrets`.

## API response behavior

- `POST /api/tests` returns `201` and `{ "job": { "id": "…", "status": "QUEUED" } }`.
- `GET /api/tests/{id}` returns the owned job state and a useful `error_message` on execution failure.
- `GET /api/tests/{id}/results` returns `execution_succeeded`, `thresholds_passed`, metrics, and threshold evaluation.
- Invalid JSON/configuration returns `400`; missing/invalid credentials return `401`; insufficient scope or foreign resources return `403`; unknown IDs return `404`; quota exhaustion returns `429`; unavailable services return `503`.

## Local mocked request smoke test

With the backend running and a valid CI token in the environment, set `PERTAAS_API_URL` and send a small request:

```sh
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer $PERTAAS_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"CI smoke","url":"https://test.k6.io","method":"GET","virtual_users":1,"duration_seconds":5,"timeout_seconds":5,"thresholds":{"p95_latency_ms":1000,"max_error_rate":1}}' \
  "$PERTAAS_API_URL/api/tests"
```

Use the returned job ID with the status and results endpoints above. A missing scope, invalid request, or concurrency limit should return a non-success HTTP response with a JSON `error` field; the example workflow surfaces that message without printing the bearer token.
