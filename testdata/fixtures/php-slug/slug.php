<?php

// A small text kit used as a go-anything fixture.

/**
 * Turn text into a URL slug. Only ASCII letters and digits survive.
 *
 * @param string $s
 * @param string $sep
 * @return string
 */
function slugify(string $s, string $sep = '-'): string
{
    if ($sep === '') {
        throw new InvalidArgumentException('separator must not be empty');
    }
    $words = preg_split('/[^a-z0-9]+/', strtolower($s), -1, PREG_SPLIT_NO_EMPTY);
    return implode($sep, $words);
}

/**
 * Cut text to at most n characters.
 *
 * @param string $s
 * @param int $n
 * @return string
 */
function truncate_text(string $s, int $n): string
{
    if ($n < 0) {
        throw new RangeException('n must not be negative');
    }
    $chars = preg_split('//u', $s, -1, PREG_SPLIT_NO_EMPTY);
    return implode('', array_slice($chars, 0, $n));
}

/**
 * Arithmetic mean.
 *
 * @param float[] $xs
 * @return float
 */
function mean(array $xs): float
{
    if (count($xs) === 0) {
        throw new RangeException('mean of an empty list');
    }
    $sum = 0.0;
    foreach ($xs as $x) {
        $sum += $x;
    }
    return $sum / count($xs);
}

/**
 * Keep v between lo and hi.
 *
 * @param int $v
 * @param int $lo
 * @param int $hi
 * @return int
 */
function clamp_int(int $v, int $lo, int $hi): int
{
    if ($lo > $hi) {
        throw new InvalidArgumentException('lo must not exceed hi');
    }
    return max($lo, min($hi, $v));
}
