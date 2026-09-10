// k6 load test: 1,000 bid requests per second against the gateway.
//
//   k6 run loadtest/bid.js
//   k6 run -e BASE_URL=https://your-gateway.up.railway.app -e RATE=1000 loadtest/bid.js
//
// "constant-arrival-rate" is open-loop: k6 starts RATE iterations every
// second no matter how slow the server is, so slowness shows up as latency
// instead of silently lowering the request rate.
import http from 'k6/http';
import { check } from 'k6';

const BASE_URL = __ENV.BASE_URL || 'http://localhost:8080';
const RATE = Number(__ENV.RATE || 1000);

export const options = {
  scenarios: {
    bids: {
      executor: 'constant-arrival-rate',
      rate: RATE,
      timeUnit: '1s',
      duration: __ENV.DURATION || '30s',
      preAllocatedVUs: 200,
      maxVUs: 1000,
    },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],   // <1% errors
    http_req_duration: ['p(99)<100'], // p99 under the 100ms budget
  },
};

const categories = ['sports', 'news', 'tech', 'travel'];

export default function () {
  const body = JSON.stringify({
    ad_slot_id: `slot-${Math.floor(Math.random() * 50)}`,
    user_id: `user-${Math.floor(Math.random() * 10000)}`,
    category: categories[Math.floor(Math.random() * categories.length)],
  });
  const res = http.post(`${BASE_URL}/bid`, body, {
    headers: { 'Content-Type': 'application/json' },
  });
  check(res, {
    'status is 200': (r) => r.status === 200,
    'has a decision': (r) => r.json('filled') !== undefined,
  });
}
