import test from 'node:test';
import assert from 'node:assert/strict';
import { slugify, truncate, mean } from './slug.js';

test('slugify', () => {
  assert.equal(slugify('Hello World'), 'hello-world');
  assert.throws(() => slugify('x', ''), TypeError);
});

test('truncate', () => {
  assert.equal(truncate('abcdef', 3), 'abc');
  assert.throws(() => truncate('x', -1), RangeError);
});

test('mean', () => {
  assert.equal(mean([1, 2, 3]), 2);
});
