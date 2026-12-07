<?php
// go-anything driver for PHP 8.1+. A copy lives in go/<unit>/.go-anything/.
//
// Subcommands: exports, record, serve, bench, scan. No dependencies.
// Units are files whose top-level (global, not namespaced) functions are the
// exports. Discovery reads tokens; it never runs the unit.

// The protocol goes straight to STDOUT. Everything the unit prints goes through
// output buffers, so it is captured per call or discarded.
if (getenv('GO_ANYTHING_CAPTURE_CHILD') !== '1') { // capture.php only borrows the codec
    ob_start();
}

final class GaUnencodable extends \Exception
{
}

final class GaDrop extends \Exception
{
}

final class GaDriver
{
    public const BEGIN_MARK = '>>> go-anything:';
    public const END_MARK = '<<< go-anything:';

    /** @var string[] */
    private static array $names = [];

    // ---------- tagged value codec ----------
    public static function encStr(string $s): string
    {
        if (preg_match('//u', $s) !== 1) {
            throw new GaUnencodable('string is not valid UTF-8');
        }
        $j = json_encode($s, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
        if ($j === false) {
            throw new GaUnencodable('string cannot be encoded');
        }
        return $j;
    }

    public static function encFloat(float $f): string
    {
        if (is_nan($f)) {
            return '{"$t":"nan"}';
        }
        if (is_infinite($f)) {
            return $f > 0 ? '{"$t":"inf"}' : '{"$t":"-inf"}';
        }
        if ($f === 0.0 && (string) $f === '-0') {
            return '{"$t":"-0"}';
        }
        $s = json_encode($f);
        if ($s === false) {
            throw new GaUnencodable('float cannot be encoded');
        }
        if (strpos($s, '.') === false && stripos($s, 'e') === false) {
            $s .= '.0';
        }
        return $s;
    }

    /** @param array<int,mixed> $stack */
    public static function encode(mixed $v, array $stack = []): string
    {
        if ($v === null) {
            return 'null';
        }
        if (is_bool($v)) {
            return $v ? 'true' : 'false';
        }
        if (is_int($v)) {
            return (string) $v;
        }
        if (is_float($v)) {
            return self::encFloat($v);
        }
        if (is_string($v)) {
            if (preg_match('//u', $v) === 1) {
                return self::encStr($v);
            }
            return '{"$t":"bytes","b64":"' . base64_encode($v) . '"}';
        }
        if ($v instanceof \DateTimeInterface) {
            $u = \DateTimeImmutable::createFromInterface($v)->setTimezone(new \DateTimeZone('UTC'));
            return '{"$t":"date","v":"' . $u->format('Y-m-d\TH:i:s.u') . '000Z"}';
        }
        if ($v instanceof \Closure || is_resource($v)) {
            throw new GaUnencodable('callables and resources cannot be recorded');
        }
        if (is_array($v)) {
            $stack[] = 1;
            if (count($stack) > 64) {
                throw new GaUnencodable('nesting is too deep');
            }
            if (array_is_list($v)) {
                $parts = [];
                foreach ($v as $x) {
                    $parts[] = self::encode($x, $stack);
                }
                return '[' . implode(',', $parts) . ']';
            }
            $allStrings = true;
            foreach (array_keys($v) as $k) {
                if (!is_string($k)) {
                    $allStrings = false;
                    break;
                }
            }
            if ($allStrings) {
                $fields = [];
                foreach ($v as $k => $x) {
                    $fields[] = [self::encStr((string) $k), self::encode($x, $stack)];
                }
                if (array_key_exists('$t', $v)) {
                    $entries = [];
                    foreach ($fields as $f) {
                        $entries[] = '[' . $f[0] . ',' . $f[1] . ']';
                    }
                    return '{"$t":"object","entries":[' . implode(',', $entries) . ']}';
                }
                $body = [];
                foreach ($fields as $f) {
                    $body[] = $f[0] . ':' . $f[1];
                }
                return '{' . implode(',', $body) . '}';
            }
            $entries = [];
            foreach ($v as $k => $x) {
                $entries[] = '[' . self::encode($k, $stack) . ',' . self::encode($x, $stack) . ']';
            }
            return '{"$t":"map","entries":[' . implode(',', $entries) . ']}';
        }
        if (is_object($v)) {
            $vars = get_object_vars($v);
            if ($vars === []) {
                throw new GaUnencodable(get_class($v) . ' values cannot be recorded');
            }
            $stack[] = 1;
            $fields = [];
            foreach ($vars as $k => $x) {
                $fields[] = self::encStr((string) $k) . ':' . self::encode($x, $stack);
            }
            return '{"$t":"instance","class":' . self::encStr(get_class($v)) . ',"fields":{' . implode(',', $fields) . '}}';
        }
        throw new GaUnencodable(gettype($v) . ' values cannot be recorded');
    }

    public static function decode(mixed $j): mixed
    {
        if (!is_array($j)) {
            return $j;
        }
        if (array_key_first($j) === '$t') {
            return self::decodeTagged($j);
        }
        $out = [];
        foreach ($j as $k => $v) {
            $out[$k] = self::decode($v);
        }
        return $out;
    }

    /** @param array<string,mixed> $j */
    private static function decodeTagged(array $j): mixed
    {
        switch ($j['$t']) {
            case 'nan':
                return NAN;
            case 'inf':
                return INF;
            case '-inf':
                return -INF;
            case '-0':
                return -0.0;
            case 'undefined':
                return null;
            case 'int':
            case 'bigint':
                $s = (string) $j['v'];
                return (string) (int) $s === $s ? (int) $s : (float) $s;
            case 'bytes':
                return (string) base64_decode((string) $j['b64'], true);
            case 'date':
                return new \DateTimeImmutable((string) $j['v']);
            case 'tuple':
            case 'set':
                return array_map([self::class, 'decode'], $j['items']);
            case 'map':
                $m = [];
                foreach ($j['entries'] as $e) {
                    $k = self::decode($e[0]);
                    $m[is_int($k) ? $k : (string) $k] = self::decode($e[1]);
                }
                return $m;
            case 'object':
                $o = [];
                foreach ($j['entries'] as $e) {
                    $o[(string) $e[0]] = self::decode($e[1]);
                }
                return $o;
            case 'instance':
                return array_map([self::class, 'decode'], $j['fields']);
        }
        throw new \InvalidArgumentException('unknown tag ' . (string) $j['$t']);
    }

    // ---------- source helpers ----------
    public static function stripBlock(string $source): string
    {
        if (strpos($source, self::BEGIN_MARK) === false) {
            return $source;
        }
        $out = [];
        $inside = false;
        foreach (preg_split('/(?<=\n)/', $source, -1, PREG_SPLIT_NO_EMPTY) as $line) {
            if (!$inside && strpos($line, self::BEGIN_MARK) !== false) {
                $inside = true;
            } elseif ($inside && strpos($line, self::END_MARK) !== false) {
                $inside = false;
            } elseif (!$inside) {
                $out[] = $line;
            }
        }
        // enable renames each export to __ga_orig_<name>; undo that.
        return (string) preg_replace('/(function\s+&?\s*)__ga_orig_/', '$1', implode('', $out));
    }

    private static function relOf(string $unit, string $repo): string
    {
        $prefix = rtrim($repo, '/') . '/';
        return strpos($unit, $prefix) === 0 ? substr($unit, strlen($prefix)) : $unit;
    }

    // ---------- hints ----------
    public static function hintOfType(?string $type): string
    {
        if ($type === null || trim($type) === '') {
            return 'any';
        }
        $t = trim($type);
        $nullable = false;
        if ($t[0] === '?') {
            $nullable = true;
            $t = substr($t, 1);
        }
        if (strpos($t, '|') !== false) {
            $parts = array_values(array_filter(explode('|', $t), static fn ($p) => strtolower(trim($p)) !== 'null'));
            if (count($parts) !== count(explode('|', $t))) {
                $nullable = true;
            }
            $t = count($parts) === 1 ? trim($parts[0]) : 'mixed';
        }
        $lower = strtolower($t);
        $h = 'any';
        if (preg_match('/^(.+)\[\]$/', $t, $m) === 1) {
            $h = 'list<' . self::hintOfType($m[1]) . '>';
        } elseif (preg_match('/^array<\s*(?:string|int)\s*,\s*(.+)>$/i', $t) === 1) {
            $h = 'dict';
        } elseif (preg_match('/^(?:array|list)<\s*(.+)>$/i', $t, $m) === 1) {
            $h = 'list<' . self::hintOfType($m[1]) . '>';
        } else {
            switch ($lower) {
                case 'string':
                    $h = 'string';
                    break;
                case 'int':
                case 'integer':
                    $h = 'int';
                    break;
                case 'float':
                case 'double':
                    $h = 'float';
                    break;
                case 'bool':
                case 'boolean':
                case 'true':
                case 'false':
                    $h = 'bool';
                    break;
                case 'array':
                    $h = 'list<any>';
                    break;
                case 'callable':
                case 'closure':
                case '\closure':
                    $h = 'function';
                    break;
                default:
                    $h = 'any';
            }
        }
        return $nullable && $h !== 'any' && substr($h, -1) !== '?' ? $h . '?' : $h;
    }

    private static function literalHint(mixed $v): string
    {
        if (is_bool($v)) {
            return 'bool';
        }
        if (is_int($v)) {
            return 'int';
        }
        if (is_float($v)) {
            return 'float';
        }
        if (is_string($v)) {
            return 'string';
        }
        if (is_array($v)) {
            return 'list<any>';
        }
        return 'any';
    }

    /** @return array{0: array<string,string>, 1: ?string} */
    private static function docTags(?string $doc): array
    {
        $params = [];
        $ret = null;
        if ($doc === null) {
            return [$params, $ret];
        }
        foreach (preg_split('/\R/', $doc) as $line) {
            if (preg_match('/@param\s+(\S+)\s+\$(\w+)/', $line, $m) === 1) {
                $params[$m[2]] = $m[1];
            } elseif (preg_match('/@return\s+(\S+)/', $line, $m) === 1) {
                $ret = $m[1];
            }
        }
        return [$params, $ret];
    }

    // ---------- discovery by tokens ----------
    /**
     * @param \PhpToken[] $tokens
     * @return array{0: array<int,array<string,mixed>>, 1: array<int,array<string,string>>}
     */
    public static function discover(string $unit, string $repo): array
    {
        $source = self::stripBlock((string) file_get_contents($unit));
        $tokens = \PhpToken::tokenize($source);
        $n = count($tokens);
        $rel = self::relOf($unit, $repo);
        $exports = [];
        $kept = [];
        $depth = 0;
        $namespaced = false;
        for ($i = 0; $i < $n; $i++) {
            $tok = $tokens[$i];
            if ($tok->is('{') || $tok->is(T_CURLY_OPEN) || $tok->is(T_DOLLAR_OPEN_CURLY_BRACES)) {
                $depth++;
                continue;
            }
            if ($tok->is('}')) {
                $depth--;
                continue;
            }
            if ($depth !== 0) {
                continue;
            }
            if ($tok->is(T_NAMESPACE)) {
                $j = self::nextSignificant($tokens, $i + 1);
                if ($j < $n && !$tokens[$j]->is(T_NS_SEPARATOR)) {
                    $namespaced = true;
                }
                continue;
            }
            if ($tok->is([T_CLASS, T_INTERFACE, T_TRAIT, T_ENUM])) {
                $prev = self::prevSignificant($tokens, $i - 1);
                if ($prev >= 0 && $tokens[$prev]->is(T_DOUBLE_COLON)) {
                    continue;
                }
                $j = self::nextSignificant($tokens, $i + 1);
                if ($j < $n && $tokens[$j]->is(T_STRING) && $tokens[$j]->text[0] !== '_') {
                    $kept[] = ['name' => $tokens[$j]->text, 'reason' => 'class export: only top-level functions are supported'];
                }
                continue;
            }
            if (!$tok->is(T_FUNCTION)) {
                continue;
            }
            $j = self::nextSignificant($tokens, $i + 1);
            if ($j < $n && $tokens[$j]->is('&')) {
                $j = self::nextSignificant($tokens, $j + 1);
            }
            if ($j >= $n || !$tokens[$j]->is(T_STRING)) {
                continue; // a closure
            }
            $name = $tokens[$j]->text;
            $line = $tokens[$j]->line;
            $k = self::nextSignificant($tokens, $j + 1);
            if ($k >= $n || !$tokens[$k]->is('(')) {
                continue;
            }
            [$rawParams, $close] = self::paramTokens($tokens, $k);
            $ret = null;
            $b = self::nextSignificant($tokens, $close + 1);
            if ($b < $n && $tokens[$b]->is(':')) {
                $typeText = '';
                $b++;
                while ($b < $n && !$tokens[$b]->is('{') && !$tokens[$b]->is(';')) {
                    $typeText .= $tokens[$b]->text;
                    $b++;
                }
                $ret = trim($typeText);
            }
            $bodyStart = $b;
            $bodyEnd = $bodyStart;
            if ($bodyStart < $n && $tokens[$bodyStart]->is('{')) {
                $d = 0;
                for ($bodyEnd = $bodyStart; $bodyEnd < $n; $bodyEnd++) {
                    $t = $tokens[$bodyEnd];
                    if ($t->is('{') || $t->is(T_CURLY_OPEN) || $t->is(T_DOLLAR_OPEN_CURLY_BRACES)) {
                        $d++;
                    } elseif ($t->is('}')) {
                        $d--;
                        if ($d === 0) {
                            break;
                        }
                    }
                }
            }
            $body = array_slice($tokens, $bodyStart, max(0, $bodyEnd - $bodyStart + 1));
            $doc = null;
            $p = self::prevSignificantOrDoc($tokens, $i - 1);
            if ($p >= 0 && $tokens[$p]->is(T_DOC_COMMENT)) {
                $doc = $tokens[$p]->text;
            }
            // continue scanning after the body; the body depth is skipped here
            $i = $bodyEnd;
            if ($name[0] === '_') {
                continue;
            }
            $analysis = self::analyze($name, $line, $rawParams, $ret, $doc, $body, $namespaced, $rel);
            if ($analysis[0] !== null) {
                $exports[] = $analysis[0];
            } else {
                $kept[] = $analysis[1];
            }
        }
        usort($kept, static fn ($a, $b) => strcmp($a['name'], $b['name']));
        return [$exports, $kept];
    }

    private static function nextSignificant(array $tokens, int $i): int
    {
        $n = count($tokens);
        while ($i < $n && $tokens[$i]->is([T_WHITESPACE, T_COMMENT])) {
            $i++;
        }
        return $i;
    }

    private static function prevSignificant(array $tokens, int $i): int
    {
        while ($i >= 0 && $tokens[$i]->is([T_WHITESPACE, T_COMMENT, T_DOC_COMMENT])) {
            $i--;
        }
        return $i;
    }

    private static function prevSignificantOrDoc(array $tokens, int $i): int
    {
        while ($i >= 0 && $tokens[$i]->is([T_WHITESPACE, T_COMMENT])) {
            $i--;
        }
        return $i;
    }

    /**
     * Split the parameter list that starts at the "(" token $open into one token
     * list per parameter. Returns the lists and the index of the closing ")".
     *
     * @return array{0: array<int,array<int,\PhpToken>>, 1: int}
     */
    private static function paramTokens(array $tokens, int $open): array
    {
        $n = count($tokens);
        $depth = 0;
        $cur = [];
        $all = [];
        $i = $open;
        for (; $i < $n; $i++) {
            $t = $tokens[$i];
            if ($t->is('(') || $t->is('[')) {
                $depth++;
                if ($depth === 1) {
                    continue;
                }
            } elseif ($t->is(')') || $t->is(']')) {
                $depth--;
                if ($depth === 0) {
                    break;
                }
            } elseif ($t->is(',') && $depth === 1) {
                $all[] = $cur;
                $cur = [];
                continue;
            }
            if (!$t->is([T_WHITESPACE])) {
                $cur[] = $t;
            }
        }
        if ($cur !== []) {
            $all[] = $cur;
        }
        return [$all, $i];
    }

    /**
     * @param array<int,array<int,\PhpToken>> $rawParams
     * @param \PhpToken[] $body
     * @return array{0: ?array<string,mixed>, 1: ?array<string,string>}
     */
    private static function analyze(string $name, int $line, array $rawParams, ?string $ret, ?string $doc, array $body, bool $namespaced, string $rel): array
    {
        [$tags, $retTag] = self::docTags($doc);
        $params = [];
        $reason = $namespaced ? 'namespaced function: only global functions are supported' : null;
        $mutates = [];
        foreach ($rawParams as $toks) {
            $typeText = '';
            $varName = null;
            $byRef = false;
            $variadic = false;
            $default = [];
            $seenEq = false;
            foreach ($toks as $t) {
                if ($seenEq) {
                    $default[] = $t;
                    continue;
                }
                if ($t->is('=')) {
                    $seenEq = true;
                } elseif ($t->is(T_VARIABLE)) {
                    $varName = ltrim($t->text, '$');
                } elseif ($t->is('&')) {
                    $byRef = true;
                } elseif ($t->is(T_ELLIPSIS)) {
                    $variadic = true;
                } elseif ($varName === null && !$t->is([T_PUBLIC, T_PROTECTED, T_PRIVATE, T_READONLY])) {
                    $typeText .= $t->text;
                }
            }
            if ($varName === null) {
                continue;
            }
            if ($variadic) {
                $reason ??= 'takes variadic arguments';
                continue;
            }
            $hint = $typeText !== '' ? self::hintOfType($typeText) : 'any';
            if ($hint === 'list<any>' && isset($tags[$varName])) {
                $hint = self::hintOfType($tags[$varName]);
            } elseif ($hint === 'any' && isset($tags[$varName])) {
                $hint = self::hintOfType($tags[$varName]);
            }
            [$isLit, $lit] = self::literal($default);
            if ($isLit && $hint === 'any') {
                $hint = self::literalHint($lit);
            }
            if ($hint === 'function' || preg_match('/^(cb|callback|fn|func|handler|listener|predicate|reducer|mapper|comparator|on_\w+)$/', $varName) === 1) {
                $reason ??= 'takes a callback (' . $varName . ')';
            }
            if ($byRef) {
                $mutates[] = $varName;
            }
            $params[] = [
                'name' => $varName, 'hint' => $hint, 'native' => $typeText,
                'optional' => $seenEq, 'default' => $isLit ? self::defaultJson($lit) : null, 'out' => false,
            ];
        }
        $throws = [];
        $prints = false;
        $count = count($body);
        for ($i = 0; $i < $count; $i++) {
            $t = $body[$i];
            if ($t->is(T_YIELD) || $t->is(T_YIELD_FROM)) {
                $reason ??= 'returns a generator';
            } elseif ($t->is(T_GLOBAL)) {
                $reason ??= 'writes module state (global)';
            } elseif ($t->is(T_VARIABLE) && in_array($t->text, ['$_ENV', '$_SERVER'], true)) {
                $reason ??= 'reads the environment ($_ENV)';
            } elseif ($t->is(T_STRING) && strtolower($t->text) === 'getenv') {
                $reason ??= 'reads the environment (getenv)';
            } elseif ($t->is([T_ECHO, T_PRINT])) {
                $prints = true;
            } elseif ($t->is(T_STRING) && in_array(strtolower($t->text), ['print_r', 'var_dump', 'printf', 'vprintf', 'var_export'], true)) {
                $prints = true;
            } elseif ($t->is(T_THROW)) {
                $j = $i + 1;
                while ($j < $count && $body[$j]->is([T_WHITESPACE, T_COMMENT])) {
                    $j++;
                }
                if ($j < $count && $body[$j]->is(T_NEW)) {
                    $j++;
                    while ($j < $count && $body[$j]->is(T_WHITESPACE)) {
                        $j++;
                    }
                    if ($j < $count && $body[$j]->is([T_STRING, T_NAME_QUALIFIED, T_NAME_FULLY_QUALIFIED])) {
                        $throws[] = ['type' => ltrim($body[$j]->text, '\\'), 'line' => $t->line];
                    }
                }
            }
        }
        if ($reason !== null) {
            return [null, ['name' => $name, 'reason' => $reason]];
        }
        usort($throws, static fn ($a, $b) => [$a['line'], $a['type']] <=> [$b['line'], $b['type']]);
        sort($mutates);
        return [[
            'name' => $name, 'owner' => '', 'file' => $rel, 'line' => $line, 'params' => $params,
            'returns_hint' => self::hintOfType($ret ?? $retTag), 'throws' => $throws, 'mutates' => $mutates,
            'prints' => $prints, 'async' => false,
        ], null];
    }

    /**
     * @param \PhpToken[] $toks
     * @return array{0: bool, 1: mixed}
     */
    private static function literal(array $toks): array
    {
        $toks = array_values(array_filter($toks, static fn ($t) => !$t->is([T_WHITESPACE, T_COMMENT])));
        $c = count($toks);
        if ($c === 0) {
            return [false, null];
        }
        $neg = false;
        $i = 0;
        if ($toks[0]->is('-') || $toks[0]->is('+')) {
            $neg = $toks[0]->is('-');
            $i = 1;
        }
        if ($c - $i === 1) {
            $t = $toks[$i];
            if ($t->is(T_LNUMBER)) {
                $v = (int) $t->text;
                return [true, $neg ? -$v : $v];
            }
            if ($t->is(T_DNUMBER)) {
                $v = (float) $t->text;
                return [true, $neg ? -$v : $v];
            }
            if ($neg) {
                return [false, null];
            }
            if ($t->is(T_CONSTANT_ENCAPSED_STRING)) {
                $q = $t->text[0];
                $inner = substr($t->text, 1, -1);
                $inner = $q === "'" ? str_replace(["\\'", '\\\\'], ["'", '\\'], $inner) : stripcslashes($inner);
                return [true, $inner];
            }
            if ($t->is(T_STRING)) {
                $l = strtolower($t->text);
                if ($l === 'null') {
                    return [true, null];
                }
                if ($l === 'true') {
                    return [true, true];
                }
                if ($l === 'false') {
                    return [true, false];
                }
            }
        }
        if (!$neg && $c === 2 && $toks[0]->is('[') && $toks[1]->is(']')) {
            return [true, []];
        }
        return [false, null];
    }

    private static function defaultJson(mixed $v): mixed
    {
        return json_decode(self::encode($v), true);
    }

    // ---------- scan ----------
    /** @return array<string,mixed> */
    public static function scanOne(string $repo, string $rel): array
    {
        $path = $repo . '/' . $rel;
        $source = self::stripBlock((string) file_get_contents($path));
        $local = [];
        $external = [];
        if (preg_match_all('/\b(?:require|include)(?:_once)?\s*\(?\s*(?:__DIR__\s*\.\s*)?[\'"]([^\'"]+\.php)[\'"]/', $source, $m) > 0) {
            foreach ($m[1] as $p) {
                $cand = realpath(dirname($path) . '/' . ltrim($p, '/'));
                if ($cand !== false && strpos($cand, $repo . '/') === 0 && self::relOf($cand, $repo) !== $rel) {
                    $local[self::relOf($cand, $repo)] = true;
                }
            }
        }
        if (preg_match_all('/^\s*use\s+([A-Za-z_][\w]*)\\\\/m', $source, $m) > 0) {
            foreach ($m[1] as $vendor) {
                $external[strtolower($vendor)] = true;
            }
        }
        $risk = [
            'filesystem' => '/\b(fopen|file_put_contents|file_get_contents|unlink|mkdir|rmdir|rename|copy|touch|tempnam)\s*\(/',
            'network' => '/\b(curl_init|fsockopen|stream_socket_client|socket_create)\s*\(|https?:\/\//',
            'subprocess' => '/\b(exec|shell_exec|system|passthru|proc_open|popen)\s*\(|`/',
            'randomness' => '/\b(rand|mt_rand|random_int|random_bytes|shuffle|array_rand|uniqid|lcg_value)\s*\(/',
            'clock' => '/\b(time|date|microtime|hrtime|strtotime|gmdate)\s*\(|new\s+\\\\?DateTime/',
        ];
        $risks = [];
        foreach ($risk as $name => $re) {
            if (preg_match($re, $source) === 1) {
                $risks[] = $name;
            }
        }
        $env = preg_match_all('/\bgetenv\s*\(|\$_ENV|\$_SERVER/', $source);
        if ($env > 0) {
            $risks[] = 'environment';
        }
        sort($risks);
        $keysLocal = array_keys($local);
        $keysExternal = array_keys($external);
        sort($keysLocal);
        sort($keysExternal);
        return [
            'unit' => $rel, 'size' => strlen($source), 'lines' => substr_count($source, "\n") + 1,
            'imports' => ['local' => $keysLocal, 'external' => $keysExternal],
            'regex' => preg_match('/\bpreg_\w+\s*\(/', $source) === 1, 'env_reads' => (int) $env, 'risks' => $risks,
        ];
    }

    // ---------- execution ----------
    public static function loadUnit(string $unit, string $repo): void
    {
        $autoload = $repo . '/vendor/autoload.php';
        if (is_file($autoload)) {
            require_once $autoload;
        }
        ob_start();
        try {
            require_once $unit;
        } finally {
            ob_end_clean();
        }
        [$exports] = self::discover($unit, $repo);
        self::$names = [];
        foreach ($exports as $e) {
            if (function_exists($e['name'])) {
                self::$names[] = $e['name'];
            }
        }
    }

    /** @return array{0: string, 1: array<int,string>, 2: string} */
    public static function execute(string $name, array $raw): array
    {
        if (!in_array($name, self::$names, true)) {
            throw new GaDrop($name . ' is not an exported function');
        }
        $args = [];
        foreach ($raw as $a) {
            $args[] = self::decode($a);
        }
        ob_start();
        $thrown = null;
        $result = null;
        try {
            $result = $name(...$args);
        } catch (\Throwable $e) {
            $thrown = $e;
        }
        $out = (string) ob_get_clean();
        try {
            $after = [];
            foreach ($args as $a) {
                $after[] = self::encode($a);
            }
        } catch (GaUnencodable $e) {
            throw new GaDrop('arguments after the call: ' . $e->getMessage());
        }
        try {
            if ($thrown !== null) {
                $msg = $thrown->getMessage();
                if (preg_match('//u', $msg) !== 1) {
                    $msg = mb_convert_encoding($msg, 'UTF-8', 'UTF-8');
                }
                $res = '{"err":{"type":' . self::encStr(get_class($thrown)) . ',"message":' . self::encStr($msg) . '}}';
            } else {
                $res = '{"ok":' . self::encode($result) . '}';
            }
        } catch (GaUnencodable $e) {
            throw new GaDrop('result: ' . $e->getMessage());
        }
        if (preg_match('//u', $out) !== 1) {
            throw new GaDrop('stdout is not valid UTF-8');
        }
        return [$res, $after, $out];
    }

    private static function write(string $s): void
    {
        fwrite(STDOUT, $s . "\n");
        fflush(STDOUT);
    }

    public static function cmdRecord(string $unit, string $repo, string $inFile, string $outFile): void
    {
        self::loadUnit($unit, $repo);
        $lines = [];
        foreach (file($inFile, FILE_IGNORE_NEW_LINES) ?: [] as $l) {
            if (trim($l) === '') {
                continue;
            }
            $req = json_decode($l, true, 512, JSON_THROW_ON_ERROR);
            try {
                [$res, $after, $out] = self::execute((string) $req['fn'], $req['args']);
                $lines[] = '{"result":' . $res . ',"args_after":[' . implode(',', $after) . '],"stdout":' . self::encStr($out) . '}';
            } catch (GaDrop $e) {
                $lines[] = '{"drop":' . self::encStr($e->getMessage()) . '}';
            }
        }
        file_put_contents($outFile, $lines === [] ? '' : implode("\n", $lines) . "\n");
    }

    public static function cmdServe(string $unit, string $repo): void
    {
        self::loadUnit($unit, $repo);
        while (($line = fgets(STDIN)) !== false) {
            if (trim($line) === '') {
                continue;
            }
            try {
                $req = json_decode($line, true, 512, JSON_THROW_ON_ERROR);
            } catch (\JsonException $e) {
                self::write('{"id":null,"result":{"err":{"type":"BadRequest","message":' . self::encStr($e->getMessage()) . '}},"panic":"","args_after":[],"stdout":""}');
                continue;
            }
            $id = json_encode($req['id'] ?? null);
            if (($req['fn'] ?? '') === '__exports') {
                $names = self::$names;
                sort($names);
                self::write('{"id":' . $id . ',"result":{"ok":' . self::encode($names) . '},"panic":"","args_after":[],"stdout":""}');
                continue;
            }
            try {
                [$res, $after, $out] = self::execute((string) $req['fn'], $req['args'] ?? []);
                self::write('{"id":' . $id . ',"result":' . $res . ',"panic":"","args_after":[' . implode(',', $after) . '],"stdout":' . self::encStr($out) . '}');
            } catch (GaDrop $e) {
                self::write('{"id":' . $id . ',"result":{"err":{"type":"Unencodable","message":' . self::encStr($e->getMessage()) . '}},"panic":"","args_after":[],"stdout":""}');
            }
        }
    }

    /** @param array<int,array{0:string,1:array<int,mixed>}> $calls */
    private static function timeCalls(array $calls, callable $run): int
    {
        $sets = [];
        foreach ($calls as [$fn, $args]) {
            $sets[] = array_map([self::class, 'decode'], $args);
        }
        ob_start();
        $t0 = hrtime(true);
        foreach ($calls as $i => [$fn]) {
            try {
                $run($fn, $sets[$i]);
            } catch (\Throwable $e) {
                // an error is an outcome too
            }
        }
        $t1 = hrtime(true);
        ob_end_clean();
        return $t1 - $t0;
    }

    public static function cmdBench(string $unit, string $repo, string $casesFile, string $shim, int $passes): void
    {
        self::loadUnit($unit, $repo);
        require_once $shim;
        $calls = [];
        foreach (file($casesFile, FILE_IGNORE_NEW_LINES) ?: [] as $l) {
            if (trim($l) === '') {
                continue;
            }
            $c = json_decode($l, true, 512, JSON_THROW_ON_ERROR);
            if (in_array($c['fn'], self::$names, true)) {
                $calls[] = [$c['fn'], $c['args']];
            }
        }
        $original = static function (string $fn, array $args) {
            return $fn(...$args);
        };
        $viaShim = static function (string $fn, array $args) {
            return \GoAnything::callGo($fn, $args);
        };
        self::timeCalls($calls, $original);
        self::timeCalls($calls, $viaShim);
        $a = 0;
        $b = 0;
        for ($p = 0; $p < $passes; $p++) {
            $a += self::timeCalls($calls, $original);
            $b += self::timeCalls($calls, $viaShim);
        }
        self::write(json_encode(['calls' => count($calls), 'passes' => $passes, 'original_ns' => $a, 'shim_ns' => $b]));
    }

    public static function main(array $argv): int
    {
        $cmd = $argv[1] ?? null;
        $args = array_slice($argv, 2);
        if ($cmd === null) {
            fwrite(STDERR, "usage: driver.php exports|record|serve|bench|scan ...\n");
            return 2;
        }
        $repoEnv = getenv('GO_ANYTHING_REPO');
        $repo = realpath($repoEnv !== false && $repoEnv !== '' ? $repoEnv : ($cmd === 'exports' && isset($args[1]) ? $args[1] : (string) getcwd()));
        $repo = $repo === false ? (string) getcwd() : $repo;
        switch ($cmd) {
            case 'exports':
                [$exports, $kept] = self::discover((string) realpath($args[0]), (string) realpath($args[1] ?? $repo));
                self::write(json_encode(['module_kind' => 'php', 'exports' => $exports, 'kept' => $kept], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_PRESERVE_ZERO_FRACTION));
                return 0;
            case 'record':
                self::cmdRecord((string) realpath($args[0]), $repo, $args[1], $args[2]);
                return 0;
            case 'serve':
                self::cmdServe((string) realpath($args[0]), $repo);
                return 0;
            case 'bench':
                self::cmdBench((string) realpath($args[0]), $repo, $args[1], (string) realpath($args[2]), max(1, (int) ($args[3] ?? 3)));
                return 0;
            case 'scan':
                $repo = (string) realpath($args[0]);
                $result = [];
                foreach (preg_split('/\R/', (string) stream_get_contents(STDIN), -1, PREG_SPLIT_NO_EMPTY) as $rel) {
                    $rel = trim($rel);
                    if ($rel === '') {
                        continue;
                    }
                    $entry = ['unit' => $rel, 'error' => '', 'exports' => [], 'kept' => [], 'module_kind' => '',
                        'imports' => ['local' => [], 'external' => []], 'risks' => []];
                    try {
                        $entry = array_merge($entry, self::scanOne($repo, $rel));
                        [$exports, $kept] = self::discover($repo . '/' . $rel, $repo);
                        $entry['module_kind'] = 'php';
                        $entry['exports'] = $exports;
                        $entry['kept'] = $kept;
                    } catch (\Throwable $e) {
                        $entry['error'] = strtok($e->getMessage(), "\n");
                    }
                    $result[] = $entry;
                }
                self::write(json_encode($result, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_PRESERVE_ZERO_FRACTION));
                return 0;
        }
        fwrite(STDERR, "unknown subcommand $cmd\n");
        return 2;
    }
}

// capture.php loads this file for its codec and must not start a command.
if (getenv('GO_ANYTHING_CAPTURE_CHILD') !== '1') {
    exit(GaDriver::main($argv));
}
