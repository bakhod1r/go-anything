<?php

// The fixture's own tests: a plain script, so it needs no phpunit.
require_once __DIR__ . '/../slug.php';

function check(bool $ok, string $what): void
{
    if (!$ok) {
        fwrite(STDERR, "FAIL: $what\n");
        exit(1);
    }
}

check(slugify('Hello World') === 'hello-world', 'slugify');
check(truncate_text('abcdef', 3) === 'abc', 'truncate_text');
check(mean([1.0, 2.0, 3.0]) === 2.0, 'mean');
check(clamp_int(15, 0, 10) === 10, 'clamp_int');

try {
    slugify('x', '');
    check(false, 'an empty separator must throw');
} catch (InvalidArgumentException $e) {
    // expected
}

echo "ok\n";
