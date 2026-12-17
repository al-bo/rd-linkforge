import http from 'k6/http';
import exec from 'k6/execution';
import { Counter, Trend } from 'k6/metrics';

const links = Number(__ENV.LINKS);
const valid = new Counter('valid_redirects');
const slow = new Counter('over_5ms');
const latency = new Trend('redirect_ms', true);

export const options = {
  scenarios: {
    redirects: {
      executor: 'constant-arrival-rate',
      rate: Number(__ENV.RATE),
      timeUnit: '1s',
      duration: __ENV.SECONDS + 's',
      preAllocatedVUs: 768,
      gracefulStop: '5s',
    },
  },
  discardResponseBodies: true,
  maxRedirects: 0,
  summaryTrendStats: ['med', 'p(95)', 'p(99)', 'max'],
};

export default function () {
  const code = 'load' + (exec.scenario.iterationInTest % links);
  const response = http.get('http://app:8080/' + code, {
    redirects: 0, timeout: '2s', tags: { name: 'GET /{code}' },
  });
  valid.add(response.status === 302 &&
    response.headers.Location === 'https://example.invalid/' + code ? 1 : 0);
  const elapsed = response.timings.blocked + response.timings.duration;
  latency.add(elapsed);
  slow.add(elapsed > 5 ? 1 : 0);
}

// One k6 process per window keeps setup work out of the rate and percentiles.
export function handleSummary({ metrics, state }) {
  const time = metrics.redirect_ms.values;
  return { stdout: JSON.stringify({
    elapsed_s: state.testRunDurationMs / 1000,
    requests: metrics.http_reqs.values.count,
    valid: metrics.valid_redirects.values.count,
    over_5ms: metrics.over_5ms.values.count,
    dropped_iterations: metrics.dropped_iterations?.values.count ?? 0,
    p50_ms: time.med, p95_ms: time['p(95)'], p99_ms: time['p(99)'], max_ms: time.max,
    http_p99_ms: metrics.http_req_duration.values['p(99)'],
  }) + '\n' };
}
