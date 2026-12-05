import assert from 'node:assert/strict';
import test from 'node:test';

import { cancelRequests } from './request-cancellation.js';

test('cancels every active navigation request', () => {
  const cancelled = [];
  cancelRequests([
    { cancel: () => cancelled.push('packages') },
    { cancel: () => cancelled.push('status') },
  ]);
  assert.deepEqual(cancelled, ['packages', 'status']);
});
