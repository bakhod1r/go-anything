<?php
// go-anything shim for PHP.
//
// `go-anything enable` copies this file to go/<unit>/bindings/GoAnything.php and
// appends a block to the unit that renames each export to __ga_orig_<name> and
// declares a wrapper that calls GoAnything::dispatch. Do not edit the copy: run
// `go-anything enable` again to refresh it.
//
// GO_ANYTHING_MODE        go (default), shadow or original
// GO_ANYTHING_UNIT_<U>    the same, for one unit (U is the unit directory name in capitals)
// GO_ANYTHING_TRACE=1     log every call to stderr
// GO_ANYTHING_SYNC=spawn  start the worker for every call instead of keeping one

final class GoAnythingUnencodable extends \Exception
{
}

final class GoAnythingError extends \RuntimeException
{
}

final class GoAnything
{
    public const UNIT = '__GA_UNIT__';

    /** @var resource|null */
    private static $proc = null;
    /** @var array<int,resource> */
    private static array $pipes = [];
    private static int $nextId = 0;
    /** @var array<string,int> */
    private static array $logged = [];

    private static function unitDir(): string
    {
        return dirname(__DIR__);
    }

    private static function worker(): string
    {
        $env = getenv('GO_ANYTHING_WORKER');
        if (is_string($env) && $env !== '') {
            return $env;
        }
        return dirname(self::unitDir()) . '/bin/' . self::UNIT . '-worker';
    }

    // ---------- tagged value codec ----------
    private static function encStr(string $s): string
    {
        if (preg_match('//u', $s) !== 1) {
            throw new GoAnythingUnencodable('string is not valid UTF-8');
        }
        return (string) json_encode($s, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
    }

    private static function encFloat(float $f): string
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
        $s = (string) json_encode($f);
        if (strpos($s, '.') === false && stripos($s, 'e') === false) {
            $s .= '.0';
        }
        return $s;
    }

    public static function encode(mixed $v): string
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
            return preg_match('//u', $v) === 1 ? self::encStr($v) : '{"$t":"bytes","b64":"' . base64_encode($v) . '"}';
        }
        if ($v instanceof \DateTimeInterface) {
            $u = \DateTimeImmutable::createFromInterface($v)->setTimezone(new \DateTimeZone('UTC'));
            return '{"$t":"date","v":"' . $u->format('Y-m-d\TH:i:s.u') . '000Z"}';
        }
        if (is_array($v)) {
            if (array_is_list($v)) {
                return '[' . implode(',', array_map([self::class, 'encode'], $v)) . ']';
            }
            $allStrings = true;
            foreach (array_keys($v) as $k) {
                if (!is_string($k)) {
                    $allStrings = false;
                    break;
                }
            }
            $parts = [];
            if ($allStrings) {
                $tagged = array_key_exists('$t', $v);
                foreach ($v as $k => $x) {
                    $parts[] = $tagged ? '[' . self::encStr((string) $k) . ',' . self::encode($x) . ']' : self::encStr((string) $k) . ':' . self::encode($x);
                }
                return $tagged ? '{"$t":"object","entries":[' . implode(',', $parts) . ']}' : '{' . implode(',', $parts) . '}';
            }
            foreach ($v as $k => $x) {
                $parts[] = '[' . self::encode($k) . ',' . self::encode($x) . ']';
            }
            return '{"$t":"map","entries":[' . implode(',', $parts) . ']}';
        }
        throw new GoAnythingUnencodable(gettype($v) . ' values cannot be sent to the Go port');
    }

    public static function decode(mixed $j): mixed
    {
        if (!is_array($j)) {
            return $j;
        }
        if (array_key_first($j) === '$t') {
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
        return array_map([self::class, 'decode'], $j);
    }

    // ---------- mode, trace ----------
    private static function mode(): string
    {
        $per = getenv('GO_ANYTHING_UNIT_' . preg_replace('/[^A-Z0-9]/', '_', strtoupper(self::UNIT)));
        $m = strtolower((string) (is_string($per) && $per !== '' ? $per : getenv('GO_ANYTHING_MODE')));
        if ($m === '') {
            $m = 'go';
        }
        if (!in_array($m, ['go', 'shadow', 'original'], true)) {
            throw new GoAnythingError('go-anything: unknown mode "' . $m . '" (use go, shadow or original)');
        }
        return $m;
    }

    private static function trace(string $fn, string $via): void
    {
        if (getenv('GO_ANYTHING_TRACE')) {
            fwrite(STDERR, 'go-anything: ' . self::UNIT . '.' . $fn . ' -> ' . $via . "\n");
        }
    }

    private static function fail(string $msg): never
    {
        throw new GoAnythingError('go-anything: ' . $msg . ' (set GO_ANYTHING_MODE=original to bypass the Go port)');
    }

    // ---------- the worker ----------
    private static function start(): void
    {
        $spec = [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => STDERR];
        $proc = proc_open([self::worker()], $spec, self::$pipes, self::unitDir());
        if (!is_resource($proc)) {
            self::fail('cannot start the Go worker ' . self::worker());
        }
        self::$proc = $proc;
        register_shutdown_function([self::class, 'stop']);
    }

    public static function stop(): void
    {
        if (self::$proc === null) {
            return;
        }
        foreach (self::$pipes as $p) {
            if (is_resource($p)) {
                fclose($p);
            }
        }
        proc_close(self::$proc);
        self::$proc = null;
        self::$pipes = [];
    }

    /** @param string[] $encoded @return array<string,mixed> */
    private static function callWorker(string $fn, array $encoded): array
    {
        if (!file_exists(self::worker())) {
            self::fail('the Go worker ' . self::worker() . ' is missing; run `go-anything build go/' . self::UNIT . '`');
        }
        self::$nextId++;
        $line = '{"id":' . self::$nextId . ',"fn":' . json_encode($fn) . ',"args":[' . implode(',', $encoded) . "]}\n";
        if (getenv('GO_ANYTHING_SYNC') === 'spawn') {
            self::stop();
        }
        if (self::$proc === null) {
            self::start();
        }
        fwrite(self::$pipes[0], $line);
        fflush(self::$pipes[0]);
        $answer = fgets(self::$pipes[1]);
        if (getenv('GO_ANYTHING_SYNC') === 'spawn') {
            self::stop();
        }
        if ($answer === false || trim($answer) === '') {
            self::fail('the Go worker gave no answer');
        }
        return json_decode($answer, true, 512, JSON_THROW_ON_ERROR);
    }

    /** @param string[] $encoded @return array<string,mixed> */
    private static function goOutcome(string $name, array $encoded): array
    {
        $resp = self::callWorker($name, $encoded);
        if (($resp['panic'] ?? '') !== '') {
            self::fail('the Go port panicked in ' . $name . ': ' . (string) $resp['panic']);
        }
        return $resp;
    }

    private static function makeError(string $type, string $message): \Throwable
    {
        if (class_exists($type) && is_subclass_of($type, \Throwable::class)) {
            try {
                return new $type($message);
            } catch (\Throwable $e) {
                // some exception classes take other constructor arguments
            }
        }
        return new \RuntimeException($type . ': ' . $message);
    }

    /** @param array<int,mixed> $args */
    private static function viaGo(string $name, array $args): mixed
    {
        try {
            $encoded = array_map([self::class, 'encode'], $args);
        } catch (GoAnythingUnencodable $e) {
            self::fail($name . ': ' . $e->getMessage());
        }
        $resp = self::goOutcome($name, $encoded);
        $out = (string) ($resp['stdout'] ?? '');
        if ($out !== '') {
            echo $out;
        }
        $err = $resp['result']['err'] ?? null;
        if ($err !== null) {
            throw self::makeError((string) $err['type'], (string) $err['message']);
        }
        return self::decode($resp['result']['ok']);
    }

    // ---------- shadow mode ----------
    /** @param array<string,mixed> $entry */
    private static function shadowLog(array $entry): void
    {
        $dir = self::unitDir() . '/.go-anything';
        if (!is_dir($dir)) {
            @mkdir($dir, 0777, true);
        }
        @file_put_contents($dir . '/shadow.jsonl', json_encode($entry) . "\n", FILE_APPEND);
    }

    private static function key(mixed $ok, ?string $errType): string
    {
        if ($errType !== null) {
            return 'err:' . $errType;
        }
        try {
            return 'ok:' . self::encode($ok);
        } catch (GoAnythingUnencodable $e) {
            return 'ok:unencodable';
        }
    }

    /** @param string[] $encoded */
    private static function shadowFinish(string $name, array $encoded, mixed $ok, ?\Throwable $thrown): mixed
    {
        $orig = self::key($ok, $thrown === null ? null : get_class($thrown));
        try {
            $resp = self::goOutcome($name, $encoded);
            $err = $resp['result']['err'] ?? null;
            $go = self::key($err === null ? self::decode($resp['result']['ok']) : null, $err === null ? null : (string) $err['type']);
            self::$logged[$name] = (self::$logged[$name] ?? 0) + 1;
            if ($orig !== $go) {
                self::shadowLog(['v' => 1, 'unit' => self::UNIT, 'fn' => $name, 'match' => false,
                    'args' => array_map(static fn ($x) => json_decode($x, true), $encoded), 'original' => $orig, 'go' => $go]);
            } elseif (self::$logged[$name] <= 20) {
                self::shadowLog(['v' => 1, 'unit' => self::UNIT, 'fn' => $name, 'match' => true]);
            }
        } catch (\Throwable $e) {
            self::shadowLog(['v' => 1, 'unit' => self::UNIT, 'fn' => $name, 'match' => false, 'error' => $e->getMessage()]);
        }
        if ($thrown !== null) {
            throw $thrown;
        }
        return $ok;
    }

    // ---------- binding ----------
    /**
     * dispatch runs one call: through Go, through the original, or both. The
     * wrapper the enable block declares passes a closure that calls the renamed
     * original from the unit's own file, so its strict_types setting still applies.
     *
     * @param array<int,mixed> $args
     */
    public static function dispatch(string $name, array $args, \Closure $original): mixed
    {
        $mode = self::mode();
        if ($mode === 'original') {
            self::trace($name, 'original');
            return $original();
        }
        if ($mode === 'shadow') {
            self::trace($name, 'shadow');
            try {
                $encoded = array_map([self::class, 'encode'], $args);
            } catch (GoAnythingUnencodable $e) {
                return $original();
            }
            try {
                $result = $original();
            } catch (\Throwable $e) {
                return self::shadowFinish($name, $encoded, null, $e);
            }
            return self::shadowFinish($name, $encoded, $result, null);
        }
        self::trace($name, 'go');
        return self::viaGo($name, $args);
    }

    /** @param array<int,mixed> $args */
    public static function callGo(string $name, array $args): mixed
    {
        return self::viaGo($name, $args);
    }
}
