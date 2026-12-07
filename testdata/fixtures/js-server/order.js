'use strict';

function orderTotal(item, qty) {
  if (typeof item !== 'string') {
    throw new TypeError('item must be a string');
  }
  if (typeof qty !== 'number') {
    throw new TypeError('qty must be a number');
  }
  if (!Number.isInteger(qty) || qty <= 0) {
    throw new RangeError('qty must be a positive integer');
  }
  return item.length * 100 * qty;
}

module.exports = { orderTotal };
