import assert from 'node:assert/strict';
import test from 'node:test';

import { matchesDriverCategory } from './driver-filter.js';

test('active driver filter includes loaded unbound candidates', () => {
  assert.equal(matchesDriverCategory({ category: 'Wi-Fi', driver: '', candidates: [{ active: true }] }, 'Active'), true);
  assert.equal(matchesDriverCategory({ category: 'Wi-Fi', driver: '', candidates: [{ active: false }] }, 'Active'), false);
});

test('driver category filter retains normal category matching', () => {
  const device = { category: 'Wi-Fi', driver: '', candidates: [] };
  assert.equal(matchesDriverCategory(device, 'All'), true);
  assert.equal(matchesDriverCategory(device, 'Wi-Fi'), true);
  assert.equal(matchesDriverCategory(device, 'Video'), false);
});
