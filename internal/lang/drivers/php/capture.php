<?php
// go-anything capture hook for PHP, loaded with auto_prepend_file into every PHP
// process a test command starts. PHP cannot wrap a function after it is
// declared, so this replaces the "file" stream wrapper: when the unit is
// included, its source is rewritten in memory (each export is renamed and a
// recording wrapper takes its name). The file on disk is never changed.
// Each call is appended, as an input line, to GO_ANYTHING_CAPTURE_OUT.

require_once __DIR__ . '/driver.php';

final class GaCapture
{
    public static string $unit = '';
    /** @var string[] */
    public static array $names = [];
    public static string $out = '';

    /** @param array<int,mixed> $args */
    public static function record(string $name, array $args): void
    {
        try {
            $enc = [];
            foreach ($args as $a) {
                $enc[] = GaDriver::encode($a);
            }
            $line = '{"fn":' . GaDriver::encStr($name) . ',"args":[' . implode(',', $enc) . "]}\n";
            // The "file" wrapper is ours and implements no writing, so write through the native one; a plain
            // file_put_contents here fails with "stream_write is not implemented" and records nothing.
            GaFileWrapper::native(static fn () => file_put_contents(self::$out, $line, FILE_APPEND | LOCK_EX));
        } catch (\Throwable $e) {
            // an argument that cannot be recorded is skipped, never fatal
        }
    }

    public static function transform(string $src): string
    {
        $wrapped = [];
        foreach (self::$names as $n) {
            $re = '/(function\s+&?\s*)' . preg_quote($n, '/') . '(\s*\()/i';
            $count = 0;
            $src = (string) preg_replace($re, '$1__ga_orig_' . $n . '$2', $src, 1, $count);
            if ($count === 1) {
                $wrapped[] = $n;
            }
        }
        if ($wrapped === []) {
            return $src;
        }
        $inHtml = strrpos($src, '?>') !== false && strrpos($src, '?>') > (int) strrpos($src, '<?php');
        $add = $inHtml ? "<?php\n" : "\n";
        foreach ($wrapped as $n) {
            $add .= 'function ' . $n . '(...$args) { \\GaCapture::record(' . var_export($n, true) . ', $args); return __ga_orig_' . $n . "(...\$args); }\n";
        }
        return $src . $add;
    }
}

/** The "file" wrapper: native behavior, except that the unit is rewritten on include. */
final class GaFileWrapper
{
    /** @var resource|null */
    public $context;
    private string $data = '';
    private int $pos = 0;
    private mixed $dir = null;

    /** @template T @param callable():T $fn @return T */
    public static function native(callable $fn): mixed
    {
        stream_wrapper_restore('file');
        try {
            return $fn();
        } finally {
            stream_wrapper_unregister('file');
            stream_wrapper_register('file', self::class);
        }
    }

    public function stream_open(string $path, string $mode, int $options, ?string &$opened): bool
    {
        $data = self::native(static fn () => @file_get_contents($path));
        if ($data === false) {
            return false;
        }
        $real = self::native(static fn () => realpath($path));
        if ($real !== false && $real === GaCapture::$unit) {
            $data = GaCapture::transform($data);
        }
        $this->data = $data;
        $this->pos = 0;
        return true;
    }

    public function stream_read(int $count): string|false
    {
        $chunk = substr($this->data, $this->pos, $count);
        $this->pos += strlen($chunk);
        return $chunk;
    }

    public function stream_eof(): bool
    {
        return $this->pos >= strlen($this->data);
    }

    public function stream_tell(): int
    {
        return $this->pos;
    }

    public function stream_seek(int $offset, int $whence): bool
    {
        $len = strlen($this->data);
        $target = match ($whence) {
            SEEK_SET => $offset,
            SEEK_CUR => $this->pos + $offset,
            SEEK_END => $len + $offset,
            default => -1,
        };
        if ($target < 0) {
            return false;
        }
        $this->pos = $target;
        return true;
    }

    /** @return array<string,int>|false */
    public function stream_stat(): array|false
    {
        return ['size' => strlen($this->data), 'mode' => 0100644];
    }

    public function stream_set_option(int $option, int $arg1, ?int $arg2): bool
    {
        return false;
    }

    public function stream_close(): void
    {
    }

    /** @return array<string,int>|false */
    public function url_stat(string $path, int $flags): array|false
    {
        return self::native(static fn () => ($flags & STREAM_URL_STAT_QUIET) ? @stat($path) : stat($path));
    }

    public function unlink(string $path): bool
    {
        return self::native(static fn () => unlink($path));
    }

    public function rename(string $from, string $to): bool
    {
        return self::native(static fn () => rename($from, $to));
    }

    public function mkdir(string $path, int $mode, int $options): bool
    {
        return self::native(static fn () => mkdir($path, $mode, ($options & STREAM_MKDIR_RECURSIVE) !== 0));
    }

    public function rmdir(string $path, int $options): bool
    {
        return self::native(static fn () => rmdir($path));
    }

    public function dir_opendir(string $path, int $options): bool
    {
        $this->dir = self::native(static fn () => opendir($path));
        return $this->dir !== false;
    }

    public function dir_readdir(): string|false
    {
        return self::native(fn () => readdir($this->dir));
    }

    public function dir_rewinddir(): bool
    {
        self::native(fn () => rewinddir($this->dir));
        return true;
    }

    public function dir_closedir(): bool
    {
        self::native(fn () => closedir($this->dir));
        return true;
    }
}

$unit = getenv('GO_ANYTHING_CAPTURE_UNIT');
$out = getenv('GO_ANYTHING_CAPTURE_OUT');
if (is_string($unit) && $unit !== '' && is_string($out) && $out !== '') {
    $real = realpath($unit);
    GaCapture::$unit = $real === false ? $unit : $real;
    GaCapture::$out = $out;
    GaCapture::$names = array_values(array_filter(explode(',', (string) getenv('GO_ANYTHING_CAPTURE_EXPORTS'))));
    stream_wrapper_unregister('file');
    stream_wrapper_register('file', GaFileWrapper::class);
}
