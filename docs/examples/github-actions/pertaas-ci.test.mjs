import test from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { main, runCI, runCLI } from './pertaas-ci.mjs';

const token = `pts_${'a'.repeat(64)}`;
const jobId = '3b241101-e2bb-4255-8caf-4136c566a962';
const baseEnv = {
  PERTAAS_API_URL: 'https://pertaas.example.test/',
  PERTAAS_API_TOKEN: token,
  TARGET_URL: 'https://service.example.test/health',
  VUS: '10',
  DURATION: '5',
  PERTAAS_POLL_INTERVAL_SECONDS: '1',
  PERTAAS_MAX_WAIT_SECONDS: '5',
};

function fakeClient({ statuses = ['COMPLETED'], result = {}, apiError, failNetwork = false } = {}) {
  const calls = [];
  let statusIndex = 0;
  const fetch = async (url, options) => {
    calls.push({ url, options });
    if (failNetwork) throw new Error('network failure containing token=' + token);
    if (apiError) return Response.json({ error: apiError }, { status: 401 });
    if (url.endsWith('/api/tests')) return Response.json({ job: { id: jobId } }, { status: 201 });
    if (url.endsWith('/results')) return Response.json({
      job_id: jobId,
      job_status: 'COMPLETED',
      execution_succeeded: true,
      thresholds_passed: true,
      threshold_evaluation: { passed: true, conditions: [] },
      ...result,
    });
    return Response.json({ job: { id: jobId, status: statuses[Math.min(statusIndex++, statuses.length - 1)] } });
  };
  return { fetch, calls };
}

function dependencies(client, output = []) {
  let time = 0;
  return {
    fetch: client.fetch,
    sleep: async ms => { time += ms; },
    now: () => time,
    log: line => output.push(line),
    error: line => output.push(line),
    writeOutput: async (_path, line) => output.push(line),
  };
}

test('submits, polls QUEUED/RUNNING/COMPLETED, fetches results, and retains the job ID', async () => {
  const client = fakeClient({ statuses: ['QUEUED', 'RUNNING', 'COMPLETED'] });
  const output = [];
  const { jobId: returned } = await runCI({ ...baseEnv, GITHUB_OUTPUT: 'unused' }, dependencies(client, output));
  assert.equal(returned, jobId);
  assert.equal(client.calls.length, 5); // submit, three polls, final results
  assert.equal(client.calls[0].options.method, 'POST');
  assert.equal(JSON.parse(client.calls[0].options.body).thresholds.p95_latency_ms, 500);
  assert.equal(client.calls.at(-1).url, `https://pertaas.example.test/api/tests/${jobId}/results`);
  assert(output.includes(`job_id=${jobId}\n`));
  assert(client.calls.every(call => call.options.headers.authorization === `Bearer ${token}`));
  assert(!output.join('\n').includes(token));
});

for (const terminal of ['FAILED', 'CANCELLED', 'TIMED_OUT']) {
  test(`fails polling for terminal ${terminal} status`, async () => {
    const client = fakeClient({ statuses: [terminal] });
    await assert.rejects(runCI(baseEnv, dependencies(client)), new RegExp(`job ${terminal}`));
    assert.equal(client.calls.length, 2); // submit then status; no result retrieval
  });
}

test('fails when execution succeeded but persisted performance thresholds failed', async () => {
  const client = fakeClient({ result: {
    thresholds_passed: false,
    threshold_evaluation: { passed: false, conditions: [{ passed: false, label: 'p95 latency', message: 'over budget' }] },
  } });
  const output = [];
  const previousExitCode = process.exitCode;
  const code = await main(baseEnv, dependencies(client, output));
  assert.equal(code, 1);
  assert.equal(process.exitCode, 1);
  process.exitCode = previousExitCode;
  assert(output.some(line => line.includes('Performance thresholds failed')));
  assert(output.some(line => line.includes('p95 latency: over budget')));
});

test('returns failure for API/authentication errors and redacts token text', async () => {
  const client = fakeClient({ apiError: `invalid token ${token}` });
  const output = [];
  const code = await runCLI(baseEnv, dependencies(client, output));
  assert.equal(code, 1);
  assert(output.some(line => line.includes('HTTP 401')));
  assert(!output.join('\n').includes(token));
});

test('rejects cross-user job access returned by the API', async () => {
  const client = fakeClient({});
  const originalFetch = client.fetch;
  client.fetch = async (url, options) => {
    if (url.includes(`/tests/${jobId}`)) return Response.json({ error: 'forbidden' }, { status: 403 });
    return originalFetch(url, options);
  };
  await assert.rejects(runCI(baseEnv, dependencies(client)), error => error.message.includes('HTTP 403): forbidden'));
});

test('fails safely on network errors and bounded polling timeout', async () => {
  const network = fakeClient({ failNetwork: true });
  const output = [];
  assert.equal(await runCLI(baseEnv, dependencies(network, output)), 1);
  assert(output.includes('Could not reach PerTaaS API or the request timed out.'));

  const pending = fakeClient({ statuses: ['RUNNING'] });
  await assert.rejects(runCI({ ...baseEnv, PERTAAS_MAX_WAIT_SECONDS: '2' }, dependencies(pending)), /Timed out waiting/);
});

test('validates API token format and positive configuration values', async () => {
  await assert.rejects(runCI({ ...baseEnv, PERTAAS_API_TOKEN: 'bad' }), /invalid format/);
  await assert.rejects(runCI({ ...baseEnv, VUS: '0' }), /VUS must be a positive integer/);
  await assert.rejects(runCI({ ...baseEnv, PERTAAS_API_URL: 'http://pertaas.example.test' }), /must use HTTPS/);
});

test('CLI process exits non-zero for invalid CI credentials', () => {
  const script = fileURLToPath(new URL('./pertaas-ci.mjs', import.meta.url));
  const child = spawnSync(process.execPath, [script], {
    encoding: 'utf8',
    env: { ...process.env, ...baseEnv, PERTAAS_API_TOKEN: 'invalid' },
  });
  assert.equal(child.status, 1);
  assert.match(child.stderr, /invalid format/);
  assert(!child.stderr.includes(token));
});
