// A small text kit used as a go-anything fixture.

/**
 * Turn text into a URL slug.
 * @param {string} s
 * @param {string} [sep]
 * @returns {string}
 */
export function slugify(s, sep = '-') {
  if (sep.length === 0) {
    throw new TypeError('separator must not be empty');
  }
  const plain = s.normalize('NFKD').replace(/[̀-ͯ]/g, '').toLowerCase();
  const words = plain.split(/[^a-z0-9]+/).filter((w) => w !== '');
  return words.join(sep);
}

/**
 * Cut text to at most n characters.
 * @param {string} s
 * @param {number} n
 * @returns {string}
 */
export function truncate(s, n) {
  if (!Number.isInteger(n)) {
    throw new TypeError('n must be an integer');
  }
  if (n < 0) {
    throw new RangeError('n must not be negative');
  }
  return s.length <= n ? s : s.slice(0, n);
}

/**
 * Arithmetic mean.
 * @param {number[]} xs
 * @returns {number}
 */
export function mean(xs) {
  if (xs.length === 0) {
    throw new RangeError('mean of an empty list');
  }
  let sum = 0;
  for (const x of xs) {
    sum += x;
  }
  return sum / xs.length;
}

/**
 * Add noise to n.
 * @param {number} n
 * @returns {number}
 */
export function jitter(n) {
  return n + Math.random();
}

/**
 * Apply a callback to every word.
 * @param {string[]} words
 * @param {Function} callback
 * @returns {string[]}
 */
export function mapWords(words, callback) {
  return words.map(callback);
}
