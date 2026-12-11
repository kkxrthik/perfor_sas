import { appendFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';

const jobIdPattern = /^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$/;
const defaultThresholds = { p95_latency_ms: 500, p99_latency_ms: 1000, max_error_rate: 1 };

function positiveInteger(value, name, fallback, maximum = Number.MAX_SAFE_INTEGER) {
  if (value === undefined || value === '') return fallback;
  if (!/^\d+$/.test(value) || Number(value) < 1 || !Number.isSafeInteger(Number(value)) || Number(value) > maximum) {
    throw new Error(`${name} must be a positive integer no greater than ${maximum}.`);
  }
  return Number(value);
}

function redacted(message, token) {
  return token.length >= 20 ? String(message).split(token).join('[REDACTED]') : String(message);
}

async function request(fetchImpl, api, token, method, path, body, timeoutMs) {
  let response;
  try {
    response = await fetchImpl(`${api}${path}`, {
      method,
      headers: {
        authorization: `Bearer ${token}`,
        ...(body === undefined ? {} : { 'content-type': 'application/json' }),
      },
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      redirect: 'error',
      signal: AbortSignal.timeout(timeoutMs),
    });
  } catch {
    throw new Error('Could not reach PerTaaS API or the request timed out.');
  }

  let payload;
  try { payload = await response.json(); } catch { payload = {}; }
  if (!response.ok) {
    const message = redacted(payload.error ?? payload.message ?? 'request rejected', token).slice(0, 500);
    throw new Error(`PerTaaS request failed (HTTP ${response.status}): ${message}`);
  }
  return payload;
}

export async function runCI(env = process.env, deps = {}) {
  const apiRoot = env.PERTAAS_API_URL ?? '';
  const token = env.PERTAAS_API_TOKEN ?? '';
  const targetUrl = env.TARGET_URL ?? '';
  if (!apiRoot || !token || !targetUrl) throw new Error('Set PERTAAS_API_URL, PERTAAS_API_TOKEN, and TARGET_URL.');
  let parsedRoot;
  let parsedTarget;
  try { parsedRoot = new URL(apiRoot); parsedTarget = new URL(targetUrl); } catch { throw new Error('PerTaaS API URL and TARGET_URL must be valid absolute URLs.'); }
  if (parsedRoot.protocol !== 'https:' || parsedTarget.protocol !== 'https:') throw new Error('PerTaaS API URL and TARGET_URL must use HTTPS.');
  if (parsedRoot.username || parsedRoot.password || parsedRoot.search || parsedRoot.hash) throw new Error('PERTAAS_API_URL must not contain credentials, query parameters, or a fragment.');
  if (!/^pts_[a-f0-9]{64}$/.test(token)) throw new Error('PERTAAS_API_TOKEN has an invalid format.');

  const vus = positiveInteger(env.VUS, 'VUS');
  const duration = positiveInteger(env.DURATION, 'DURATION');
  const pollInterval = positiveInteger(env.PERTAAS_POLL_INTERVAL_SECONDS, 'PERTAAS_POLL_INTERVAL_SECONDS', 10, 300);
  const maxWait = positiveInteger(env.PERTAAS_MAX_WAIT_SECONDS, 'PERTAAS_MAX_WAIT_SECONDS', 900, 86400);
  const requestTimeoutMs = positiveInteger(env.PERTAAS_REQUEST_TIMEOUT_MS, 'PERTAAS_REQUEST_TIMEOUT_MS', 30000, 300000);
  const api = `${parsedRoot.origin}${parsedRoot.pathname.replace(/\/+$/, '')}/api`;
  const fetchImpl = deps.fetch ?? fetch;
  const sleep = deps.sleep ?? (ms => new Promise(resolve => setTimeout(resolve, ms)));
  const now = deps.now ?? Date.now;
  const log = deps.log ?? console.log;
  const payload = await request(fetchImpl, api, token, 'POST', '/tests', {
    name: 'GitHub Actions', url: targetUrl, method: 'GET', virtual_users: vus,
    duration_seconds: duration, timeout_seconds: 10, thresholds: defaultThresholds,
  }, requestTimeoutMs);
  const jobId = payload?.job?.id;
  if (typeof jobId !== 'string' || !jobIdPattern.test(jobId)) throw new Error('PerTaaS accepted the request but returned no valid job ID.');
  log(`PerTaaS job ID: ${jobId}`);
  if (env.GITHUB_OUTPUT) await (deps.writeOutput ?? appendFile)(env.GITHUB_OUTPUT, `job_id=${jobId}\n`);

  const deadline = now() + maxWait * 1000;
  let status;
  while (now() < deadline) {
    const remainingMs = deadline - now();
    const { job } = await request(fetchImpl, api, token, 'GET', `/tests/${jobId}`, undefined, Math.max(1, Math.min(requestTimeoutMs, remainingMs)));
    status = job?.status;
    if (status === 'COMPLETED') break;
    if (['FAILED', 'CANCELLED', 'TIMED_OUT'].includes(status)) {
      const reason = redacted(job?.error_message ?? 'no details provided', token).slice(0, 500);
      throw new Error(`PerTaaS job ${status}: ${reason}`);
    }
    if (status !== 'QUEUED' && status !== 'RUNNING') throw new Error(`PerTaaS returned an unexpected job status: ${status ?? 'missing'}`);
    await sleep(Math.min(pollInterval * 1000, Math.max(0, deadline - now())));
  }
  if (status !== 'COMPLETED') throw new Error(`Timed out waiting for PerTaaS job ${jobId}.`);

  const results = await request(fetchImpl, api, token, 'GET', `/tests/${jobId}/results`, undefined, requestTimeoutMs);
  log(redacted(JSON.stringify({
    job_id: results.job_id,
    job_status: results.job_status,
    execution_succeeded: results.execution_succeeded,
    thresholds_passed: results.thresholds_passed,
    threshold_evaluation: results.threshold_evaluation,
    results: results.results,
  }), token));
  if (results.job_status !== 'COMPLETED' || results.execution_succeeded !== true) throw new Error('PerTaaS execution did not succeed.');
  if (results.thresholds_passed !== true || results.threshold_evaluation?.passed === false) {
    log('Performance thresholds failed:');
    for (const condition of results.threshold_evaluation?.conditions ?? []) {
      if (condition.passed === false) log(`- ${condition.label}: ${condition.message}`);
    }
    throw new Error('Performance thresholds failed.');
  }
  log('PerTaaS test completed and all configured thresholds passed.');
  return { jobId, results };
}

export async function runCLI(env = process.env, deps = {}) {
  try { await runCI(env, deps); return 0; }
  catch (error) {
    const token = env.PERTAAS_API_TOKEN ?? '';
    (deps.error ?? console.error)(redacted(error.message, token));
    return 1;
  }
}

export async function main(env = process.env, deps = {}) {
  const code = await runCLI(env, deps);
  process.exitCode = code;
  return code;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main();
}
