// go-anything driver for the JVM (Java and Kotlin). A copy lives in go/<unit>/.go-anything/.
//
// Run as a single-file source program: java Driver.java <subcommand> ...
// Subcommands: exports, record, serve, bench, scan. Standard library only.
//
// A Java unit is a .java file with one public class; its exports are the public
// static methods. The driver compiles a copy of the file (without any enable
// guards) with the JDK compiler and loads it. A Kotlin unit is a .kt file that
// the user's build has compiled already; its exports are the public static
// methods of the <File>Kt class, and names, types and defaults are read from
// the `fun` declarations in the source.
import java.io.ByteArrayOutputStream;
import java.io.FileDescriptor;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.PrintStream;
import java.lang.reflect.Array;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.lang.reflect.Parameter;
import java.lang.reflect.ParameterizedType;
import java.lang.reflect.Type;
import java.math.BigDecimal;
import java.math.BigInteger;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.Collection;
import java.util.Comparator;
import java.util.IdentityHashMap;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import javax.tools.Diagnostic;
import javax.tools.DiagnosticCollector;
import javax.tools.JavaCompiler;
import javax.tools.JavaFileObject;
import javax.tools.StandardJavaFileManager;
import javax.tools.ToolProvider;

public class Driver {
    static final String BEGIN_MARK = ">>> go-anything:";
    static final String END_MARK = "<<< go-anything:";
    static PrintStream real;

    static final class Unencodable extends Exception {
        Unencodable(String m) {
            super(m);
        }
    }

    static final class Drop extends Exception {
        Drop(String m) {
            super(m);
        }
    }

    // ---------- JSON ----------
    static final class Json {
        final String s;
        int i;

        Json(String s) {
            this.s = s;
        }

        static Object parse(String text) {
            Json j = new Json(text);
            j.ws();
            Object v = j.value();
            j.ws();
            if (j.i != text.length()) {
                throw new IllegalArgumentException("trailing characters in JSON");
            }
            return v;
        }

        void ws() {
            while (i < s.length() && (s.charAt(i) == ' ' || s.charAt(i) == '\n' || s.charAt(i) == '\r' || s.charAt(i) == '\t')) {
                i++;
            }
        }

        Object value() {
            if (i >= s.length()) {
                throw new IllegalArgumentException("unexpected end of JSON");
            }
            char c = s.charAt(i);
            if (c == '{') {
                i++;
                Map<String, Object> m = new LinkedHashMap<>();
                ws();
                if (s.charAt(i) == '}') {
                    i++;
                    return m;
                }
                while (true) {
                    ws();
                    String k = string();
                    ws();
                    expect(':');
                    ws();
                    m.put(k, value());
                    ws();
                    if (s.charAt(i) == ',') {
                        i++;
                        continue;
                    }
                    expect('}');
                    return m;
                }
            }
            if (c == '[') {
                i++;
                List<Object> l = new ArrayList<>();
                ws();
                if (s.charAt(i) == ']') {
                    i++;
                    return l;
                }
                while (true) {
                    ws();
                    l.add(value());
                    ws();
                    if (s.charAt(i) == ',') {
                        i++;
                        continue;
                    }
                    expect(']');
                    return l;
                }
            }
            if (c == '"') {
                return string();
            }
            if (s.startsWith("true", i)) {
                i += 4;
                return Boolean.TRUE;
            }
            if (s.startsWith("false", i)) {
                i += 5;
                return Boolean.FALSE;
            }
            if (s.startsWith("null", i)) {
                i += 4;
                return null;
            }
            int start = i;
            boolean fp = false;
            while (i < s.length() && "+-0123456789.eE".indexOf(s.charAt(i)) >= 0) {
                if (".eE".indexOf(s.charAt(i)) >= 0) {
                    fp = true;
                }
                i++;
            }
            String num = s.substring(start, i);
            if (num.isEmpty()) {
                throw new IllegalArgumentException("unexpected character '" + c + "' in JSON");
            }
            if (fp) {
                return Double.valueOf(num);
            }
            BigInteger b = new BigInteger(num);
            return b.bitLength() < 64 ? (Object) Long.valueOf(b.longValue()) : b;
        }

        void expect(char c) {
            if (i >= s.length() || s.charAt(i) != c) {
                throw new IllegalArgumentException("expected '" + c + "' in JSON");
            }
            i++;
        }

        String string() {
            expect('"');
            StringBuilder b = new StringBuilder();
            while (true) {
                char c = s.charAt(i++);
                if (c == '"') {
                    return b.toString();
                }
                if (c != '\\') {
                    b.append(c);
                    continue;
                }
                char e = s.charAt(i++);
                switch (e) {
                    case 'n': b.append('\n'); break;
                    case 't': b.append('\t'); break;
                    case 'r': b.append('\r'); break;
                    case 'b': b.append('\b'); break;
                    case 'f': b.append('\f'); break;
                    case 'u':
                        b.append((char) Integer.parseInt(s.substring(i, i + 4), 16));
                        i += 4;
                        break;
                    default: b.append(e);
                }
            }
        }
    }

    // ---------- tagged value codec ----------
    static String encStr(String s) throws Unencodable {
        StringBuilder b = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= s.length() || !Character.isLowSurrogate(s.charAt(i + 1))) {
                    throw new Unencodable("string is not valid UTF-8");
                }
                b.append(c).append(s.charAt(++i));
                continue;
            }
            if (Character.isLowSurrogate(c)) {
                throw new Unencodable("string is not valid UTF-8");
            }
            switch (c) {
                case '"': b.append("\\\""); break;
                case '\\': b.append("\\\\"); break;
                case '\n': b.append("\\n"); break;
                case '\r': b.append("\\r"); break;
                case '\t': b.append("\\t"); break;
                case '\b': b.append("\\b"); break;
                case '\f': b.append("\\f"); break;
                default:
                    if (c < 0x20) {
                        b.append(String.format("\\u%04x", (int) c));
                    } else {
                        b.append(c);
                    }
            }
        }
        return b.append('"').toString();
    }

    static String encFloat(double d) {
        if (Double.isNaN(d)) {
            return "{\"$t\":\"nan\"}";
        }
        if (Double.isInfinite(d)) {
            return d > 0 ? "{\"$t\":\"inf\"}" : "{\"$t\":\"-inf\"}";
        }
        if (d == 0.0 && 1.0 / d < 0) {
            return "{\"$t\":\"-0\"}";
        }
        String r = Double.toString(d); // shortest text that round-trips
        if (r.indexOf('E') >= 0) {
            r = r.replace("E", "e");
            if (r.indexOf('.') < 0) {
                r = r.replace("e", ".0e");
            }
            r = r.replace("e-", "e-").replaceFirst("e(\\d)", "e+$1");
        }
        return r;
    }

    static String encode(Object v, IdentityHashMap<Object, Boolean> stack) throws Unencodable {
        if (v == null) {
            return "null";
        }
        if (v instanceof Boolean) {
            return v.toString();
        }
        if (v instanceof Byte || v instanceof Short || v instanceof Integer || v instanceof Long) {
            return v.toString();
        }
        if (v instanceof BigInteger) {
            BigInteger b = (BigInteger) v;
            return b.bitLength() < 64 ? b.toString() : "{\"$t\":\"int\",\"v\":\"" + b + "\"}";
        }
        if (v instanceof Float) {
            return encFloat(Double.parseDouble(v.toString()));
        }
        if (v instanceof Double) {
            return encFloat((Double) v);
        }
        if (v instanceof BigDecimal) {
            throw new Unencodable("BigDecimal values cannot be recorded");
        }
        if (v instanceof CharSequence || v instanceof Character) {
            return encStr(v.toString());
        }
        if (v instanceof Enum) {
            return encStr(((Enum<?>) v).name());
        }
        if (v instanceof Instant) {
            return "{\"$t\":\"date\",\"v\":\"" + v + "\"}";
        }
        if (v instanceof byte[]) {
            return "{\"$t\":\"bytes\",\"b64\":\"" + Base64.getEncoder().encodeToString((byte[]) v) + "\"}";
        }
        if (stack.containsKey(v)) {
            throw new Unencodable("cyclic value");
        }
        stack.put(v, Boolean.TRUE);
        try {
            List<String> parts = new ArrayList<>();
            if (v.getClass().isArray()) {
                int n = Array.getLength(v);
                for (int i = 0; i < n; i++) {
                    parts.add(encode(Array.get(v, i), stack));
                }
                return "[" + String.join(",", parts) + "]";
            }
            if (v instanceof Set) {
                for (Object x : (Set<?>) v) {
                    parts.add(encode(x, stack));
                }
                parts.sort(Comparator.naturalOrder());
                return "{\"$t\":\"set\",\"items\":[" + String.join(",", parts) + "],\"ordered\":false}";
            }
            if (v instanceof Iterable) {
                for (Object x : (Iterable<?>) v) {
                    parts.add(encode(x, stack));
                }
                return "[" + String.join(",", parts) + "]";
            }
            if (v instanceof Map) {
                Map<?, ?> m = (Map<?, ?>) v;
                boolean strKeys = true;
                for (Object k : m.keySet()) {
                    strKeys &= k instanceof String;
                }
                if (strKeys) {
                    boolean tagged = m.containsKey("$t");
                    for (Map.Entry<?, ?> e : m.entrySet()) {
                        String k = encStr((String) e.getKey());
                        String x = encode(e.getValue(), stack);
                        parts.add(tagged ? "[" + k + "," + x + "]" : k + ":" + x);
                    }
                    return tagged ? "{\"$t\":\"object\",\"entries\":[" + String.join(",", parts) + "]}" : "{" + String.join(",", parts) + "}";
                }
                for (Map.Entry<?, ?> e : m.entrySet()) {
                    parts.add("[" + encode(e.getKey(), stack) + "," + encode(e.getValue(), stack) + "]");
                }
                return "{\"$t\":\"map\",\"entries\":[" + String.join(",", parts) + "]}";
            }
        } finally {
            stack.remove(v);
        }
        throw new Unencodable(v.getClass().getName() + " values cannot be recorded");
    }

    static String encode(Object v) throws Unencodable {
        return encode(v, new IdentityHashMap<>());
    }

    @SuppressWarnings("unchecked")
    static Object decode(Object j) {
        if (j instanceof List) {
            List<Object> out = new ArrayList<>();
            for (Object x : (List<Object>) j) {
                out.add(decode(x));
            }
            return out;
        }
        if (j instanceof Map) {
            Map<String, Object> m = (Map<String, Object>) j;
            if (!m.isEmpty() && m.keySet().iterator().next().equals("$t")) {
                return decodeTagged(m);
            }
            Map<String, Object> out = new LinkedHashMap<>();
            for (Map.Entry<String, Object> e : m.entrySet()) {
                out.put(e.getKey(), decode(e.getValue()));
            }
            return out;
        }
        return j;
    }

    @SuppressWarnings("unchecked")
    static Object decodeTagged(Map<String, Object> j) {
        String t = (String) j.get("$t");
        switch (t) {
            case "nan": return Double.NaN;
            case "inf": return Double.POSITIVE_INFINITY;
            case "-inf": return Double.NEGATIVE_INFINITY;
            case "-0": return -0.0;
            case "undefined": return null;
            case "int":
            case "bigint": {
                BigInteger b = new BigInteger((String) j.get("v"));
                return b.bitLength() < 64 ? (Object) Long.valueOf(b.longValue()) : b;
            }
            case "bytes": return Base64.getDecoder().decode((String) j.get("b64"));
            case "date": return Instant.parse((String) j.get("v"));
            case "tuple": return decode(j.get("items"));
            case "set": return new LinkedHashSet<>((List<Object>) decode(j.get("items")));
            case "map": {
                Map<Object, Object> m = new LinkedHashMap<>();
                for (Object e : (List<Object>) j.get("entries")) {
                    List<Object> kv = (List<Object>) e;
                    m.put(decode(kv.get(0)), decode(kv.get(1)));
                }
                return m;
            }
            case "object": {
                Map<String, Object> m = new LinkedHashMap<>();
                for (Object e : (List<Object>) j.get("entries")) {
                    List<Object> kv = (List<Object>) e;
                    m.put((String) kv.get(0), decode(kv.get(1)));
                }
                return m;
            }
            case "instance": return decode(j.get("fields"));
            default: throw new IllegalArgumentException("unknown tag " + t);
        }
    }

    // ---------- converting decoded values to parameter types ----------
    static Class<?> rawOf(Type t) {
        if (t instanceof Class) {
            return (Class<?>) t;
        }
        if (t instanceof ParameterizedType) {
            return (Class<?>) ((ParameterizedType) t).getRawType();
        }
        return Object.class;
    }

    static long toLong(Object v, long min, long max, String what) throws Drop {
        if (v instanceof Long) {
            long x = (Long) v;
            if (x < min || x > max) {
                throw new Drop("argument " + x + " is out of range for " + what);
            }
            return x;
        }
        throw new Drop("expected an integer for " + what + ", got " + (v == null ? "null" : v.getClass().getSimpleName()));
    }

    @SuppressWarnings("unchecked")
    static Object convert(Object v, Type t) throws Drop {
        Class<?> c = rawOf(t);
        if (c == int.class || c == Integer.class) {
            if (v == null && c == Integer.class) {
                return null;
            }
            return (int) toLong(v, Integer.MIN_VALUE, Integer.MAX_VALUE, "int");
        }
        if (c == long.class || c == Long.class) {
            if (v == null && c == Long.class) {
                return null;
            }
            return toLong(v, Long.MIN_VALUE, Long.MAX_VALUE, "long");
        }
        if (c == short.class || c == Short.class) {
            return v == null && c == Short.class ? null : (Object) (short) toLong(v, Short.MIN_VALUE, Short.MAX_VALUE, "short");
        }
        if (c == byte.class || c == Byte.class) {
            return v == null && c == Byte.class ? null : (Object) (byte) toLong(v, Byte.MIN_VALUE, Byte.MAX_VALUE, "byte");
        }
        if (c == double.class || c == Double.class || c == float.class || c == Float.class) {
            if (v == null && !c.isPrimitive()) {
                return null;
            }
            double d;
            if (v instanceof Double) {
                d = (Double) v;
            } else if (v instanceof Long) {
                d = (Long) v;
            } else {
                throw new Drop("expected a number for " + c.getSimpleName());
            }
            return c == double.class || c == Double.class ? (Object) d : (Object) (float) d;
        }
        if (c == boolean.class || c == Boolean.class) {
            if (v == null && c == Boolean.class) {
                return null;
            }
            if (!(v instanceof Boolean)) {
                throw new Drop("expected a boolean");
            }
            return v;
        }
        if (c == char.class || c == Character.class) {
            if (v == null && c == Character.class) {
                return null;
            }
            if (!(v instanceof String) || ((String) v).codePointCount(0, ((String) v).length()) != 1 || ((String) v).length() != 1) {
                throw new Drop("expected a one-character string for char");
            }
            return ((String) v).charAt(0);
        }
        if (v == null) {
            if (c.isPrimitive()) {
                throw new Drop("null for a " + c.getName() + " parameter");
            }
            return null;
        }
        if (c == String.class || c == CharSequence.class) {
            if (!(v instanceof String)) {
                throw new Drop("expected a string");
            }
            return v;
        }
        if (c == byte[].class) {
            if (!(v instanceof byte[])) {
                throw new Drop("expected bytes");
            }
            return v;
        }
        if (c.isArray()) {
            if (!(v instanceof List)) {
                throw new Drop("expected a list for " + c.getSimpleName());
            }
            List<Object> l = (List<Object>) v;
            Object arr = Array.newInstance(c.getComponentType(), l.size());
            for (int i = 0; i < l.size(); i++) {
                Array.set(arr, i, convert(l.get(i), c.getComponentType()));
            }
            return arr;
        }
        Type elem = t instanceof ParameterizedType ? ((ParameterizedType) t).getActualTypeArguments()[0] : Object.class;
        if (Set.class.isAssignableFrom(c) || (c == Collection.class || c == Iterable.class || List.class.isAssignableFrom(c))) {
            Object src = v;
            if (!(src instanceof List) && !(src instanceof Set)) {
                throw new Drop("expected a list for " + c.getSimpleName());
            }
            Collection<Object> out = Set.class.isAssignableFrom(c) ? new LinkedHashSet<>() : new ArrayList<>();
            for (Object x : (Collection<Object>) src) {
                out.add(convert(x, elem));
            }
            return out;
        }
        if (Map.class.isAssignableFrom(c)) {
            if (!(v instanceof Map)) {
                throw new Drop("expected an object for " + c.getSimpleName());
            }
            Type val = t instanceof ParameterizedType && ((ParameterizedType) t).getActualTypeArguments().length == 2 ? ((ParameterizedType) t).getActualTypeArguments()[1] : Object.class;
            Map<Object, Object> out = new LinkedHashMap<>();
            for (Map.Entry<Object, Object> e : ((Map<Object, Object>) v).entrySet()) {
                out.put(e.getKey(), convert(e.getValue(), val));
            }
            return out;
        }
        if (c == Object.class) {
            return v;
        }
        throw new Drop("parameter type " + c.getName() + " is not supported");
    }

    // ---------- source helpers ----------
    static String stripBlock(String source) {
        if (!source.contains(BEGIN_MARK)) {
            return source;
        }
        StringBuilder out = new StringBuilder();
        boolean inside = false;
        for (String line : source.split("(?<=\n)")) {
            if (!inside && line.contains(BEGIN_MARK)) {
                inside = true;
            } else if (inside && line.contains(END_MARK)) {
                inside = false;
            } else if (!inside) {
                out.append(line);
            }
        }
        return out.toString();
    }

    static String relOf(Path unit, Path repo) {
        return repo.relativize(unit).toString().replace('\\', '/');
    }

    static int lineOf(String src, int offset) {
        int n = 1;
        for (int i = 0; i < offset && i < src.length(); i++) {
            if (src.charAt(i) == '\n') {
                n++;
            }
        }
        return n;
    }

    /** Returns the index just after the bracket that closes the one at open. Strings and comments are skipped. */
    static int matching(String s, int open, char o, char c) {
        int depth = 0;
        for (int i = open; i < s.length(); i++) {
            char ch = s.charAt(i);
            if (ch == '/' && i + 1 < s.length() && s.charAt(i + 1) == '/') {
                i = s.indexOf('\n', i);
                if (i < 0) {
                    return s.length();
                }
            } else if (ch == '/' && i + 1 < s.length() && s.charAt(i + 1) == '*') {
                i = s.indexOf("*/", i + 2);
                if (i < 0) {
                    return s.length();
                }
                i++;
            } else if (ch == '"' || ch == '\'') {
                for (i++; i < s.length() && s.charAt(i) != ch; i++) {
                    if (s.charAt(i) == '\\') {
                        i++;
                    }
                }
            } else if (ch == o) {
                depth++;
            } else if (ch == c) {
                depth--;
                if (depth == 0) {
                    return i + 1;
                }
            }
        }
        return s.length();
    }

    // ---------- loading ----------
    static final class Loaded {
        Class<?> cls;
        ClassLoader loader;
        String source; // the unit without enable guards
        Path unit;
        Path repo;
        boolean kotlin;
        Map<String, Method> methods = new LinkedHashMap<>();
        List<String> kept = new ArrayList<>();
        Map<String, String> keptReason = new LinkedHashMap<>();
    }

    static List<Path> classpathDirs(Path repo) {
        List<Path> dirs = new ArrayList<>();
        for (String rel : new String[] {"target/classes", "build/classes/java/main", "build/classes/kotlin/main", "out", "bin"}) {
            Path p = repo.resolve(rel);
            if (Files.isDirectory(p)) {
                dirs.add(p);
            }
        }
        String extra = System.getenv("GO_ANYTHING_CLASSPATH");
        if (extra != null && !extra.isEmpty()) {
            for (String e : extra.split(java.io.File.pathSeparator)) {
                if (!e.isEmpty()) {
                    dirs.add(Paths.get(e));
                }
            }
        }
        return dirs;
    }

    static List<Path> sourceRoots(Path repo) throws IOException {
        List<Path> roots = new ArrayList<>();
        for (String rel : new String[] {"src/main/java", "src/main/kotlin", "src"}) {
            if (Files.isDirectory(repo.resolve(rel))) {
                roots.add(repo.resolve(rel));
            }
        }
        roots.add(repo);
        Path go = repo.resolve("go");
        if (Files.isDirectory(go)) {
            try (java.util.stream.Stream<Path> s = Files.list(go)) {
                s.forEach(d -> {
                    Path b = d.resolve("bindings");
                    if (Files.isDirectory(b)) {
                        roots.add(b);
                    }
                });
            }
        }
        return roots;
    }

    static String joinPaths(List<Path> ps) {
        StringBuilder b = new StringBuilder();
        for (Path p : ps) {
            if (b.length() > 0) {
                b.append(java.io.File.pathSeparator);
            }
            b.append(p);
        }
        return b.toString();
    }

    static String packageOf(String src) {
        Matcher m = Pattern.compile("(?m)^\\s*package\\s+([\\w.]+)\\s*;?").matcher(src);
        return m.find() ? m.group(1) : "";
    }

    static Loaded load(Path unit, Path repo, Path shim) throws Exception {
        Loaded l = new Loaded();
        l.unit = unit;
        l.repo = repo;
        l.kotlin = unit.toString().endsWith(".kt");
        l.source = stripBlock(new String(Files.readAllBytes(unit), StandardCharsets.UTF_8));
        String pkg = packageOf(l.source);
        String base = unit.getFileName().toString().replaceFirst("\\.(java|kt)$", "");
        List<Path> cp = classpathDirs(repo);
        List<URL> urls = new ArrayList<>();
        Path out = Files.createTempDirectory("go-anything-classes");
        if (!l.kotlin) {
            JavaCompiler jc = ToolProvider.getSystemJavaCompiler();
            if (jc == null) {
                throw new IllegalStateException("javac is not available: run the driver with a JDK, not a JRE");
            }
            Path srcDir = Files.createTempDirectory("go-anything-src");
            Path copy = srcDir.resolve(pkg.isEmpty() ? "" : pkg.replace('.', '/')).resolve(base + ".java");
            Files.createDirectories(copy.getParent());
            Files.write(copy, l.source.getBytes(StandardCharsets.UTF_8));
            List<Path> roots = sourceRoots(repo);
            DiagnosticCollector<JavaFileObject> diags = new DiagnosticCollector<>();
            try (StandardJavaFileManager fm = jc.getStandardFileManager(diags, null, StandardCharsets.UTF_8)) {
                List<String> opts = new ArrayList<>(Arrays.asList("-parameters", "-proc:none", "-nowarn", "-Xlint:none", "-encoding", "UTF-8", "-d", out.toString(),
                    "-sourcepath", joinPaths(roots)));
                if (!cp.isEmpty()) {
                    opts.add("-cp");
                    opts.add(joinPaths(cp));
                }
                List<Path> files = new ArrayList<>();
                files.add(copy);
                if (shim != null) {
                    files.add(shim);
                }
                boolean ok = jc.getTask(null, fm, diags, opts, null, fm.getJavaFileObjectsFromPaths(files)).call();
                if (!ok) {
                    StringBuilder msg = new StringBuilder("compile failed:");
                    for (Diagnostic<? extends JavaFileObject> d : diags.getDiagnostics()) {
                        if (d.getKind() == Diagnostic.Kind.ERROR) {
                            msg.append("\n  ").append(d.getSource() == null ? "" : d.getSource().getName()).append(':').append(d.getLineNumber()).append(": ").append(d.getMessage(null));
                        }
                    }
                    throw new IllegalStateException(msg.toString());
                }
            }
            urls.add(out.toUri().toURL());
        }
        if (l.kotlin) {
            // Compiled Kotlin calls into kotlin-stdlib; without it every call fails with NoClassDefFoundError.
            String stdlib = System.getenv("GO_ANYTHING_KOTLIN_STDLIB");
            if (stdlib == null || stdlib.isEmpty()) {
                for (Path p : cp) {
                    if (Files.isRegularFile(p) && p.getFileName().toString().startsWith("kotlin-stdlib")) {
                        stdlib = p.toString();
                    }
                }
            }
            // Not fatal here: a unit that never touches the library still loads, and a call that does fails
            // with the message in execute() instead of being recorded as an outcome.
            if (stdlib != null && !stdlib.isEmpty()) {
                urls.add(Paths.get(stdlib).toUri().toURL());
            }
            if (shim != null) {
                // The unit is already compiled, so only the shim (goanything.GoAnything, used by bench) needs javac.
                JavaCompiler jc = ToolProvider.getSystemJavaCompiler();
                if (jc == null) {
                    throw new IllegalStateException("javac is not available: run the driver with a JDK, not a JRE");
                }
                DiagnosticCollector<JavaFileObject> diags = new DiagnosticCollector<>();
                try (StandardJavaFileManager fm = jc.getStandardFileManager(diags, null, StandardCharsets.UTF_8)) {
                    List<String> opts = new ArrayList<>(Arrays.asList("-proc:none", "-nowarn", "-Xlint:none", "-encoding", "UTF-8", "-d", out.toString()));
                    if (!jc.getTask(null, fm, diags, opts, null, fm.getJavaFileObjectsFromPaths(Arrays.asList(shim))).call()) {
                        throw new IllegalStateException("the shim did not compile: " + diags.getDiagnostics());
                    }
                }
                urls.add(out.toUri().toURL());
            }
        }
        for (Path p : cp) {
            urls.add(p.toUri().toURL());
        }
        l.loader = new URLClassLoader(urls.toArray(new URL[0]), Driver.class.getClassLoader());
        String cname = l.kotlin ? Character.toUpperCase(base.charAt(0)) + base.substring(1) + "Kt" : base;
        l.cls = Class.forName(pkg.isEmpty() ? cname : pkg + "." + cname, true, l.loader);
        return l;
    }

    // ---------- hints ----------
    static String hintOf(Type t) {
        Class<?> c = rawOf(t);
        boolean boxed = false;
        String h;
        if (c == int.class || c == long.class || c == short.class || c == byte.class) {
            h = "int";
        } else if (c == Integer.class || c == Long.class || c == Short.class || c == Byte.class) {
            h = "int";
            boxed = true;
        } else if (c == double.class || c == float.class) {
            h = "float";
        } else if (c == Double.class || c == Float.class) {
            h = "float";
            boxed = true;
        } else if (c == boolean.class) {
            h = "bool";
        } else if (c == Boolean.class) {
            h = "bool";
            boxed = true;
        } else if (c == String.class || c == CharSequence.class || c == char.class || c == Character.class) {
            h = "string";
            boxed = c == Character.class;
        } else if (c == byte[].class) {
            h = "bytes";
        } else if (c.isArray()) {
            h = "list<" + elemHint(c.getComponentType()) + ">";
        } else if (Set.class.isAssignableFrom(c)) {
            h = "set";
        } else if (Map.class.isAssignableFrom(c)) {
            h = "dict";
        } else if (c == Collection.class || c == Iterable.class || List.class.isAssignableFrom(c)) {
            Type e = t instanceof ParameterizedType ? ((ParameterizedType) t).getActualTypeArguments()[0] : Object.class;
            h = "list<" + elemHint(e) + ">";
        } else if (c == void.class) {
            return "any";
        } else {
            return "any";
        }
        return boxed && !h.endsWith("?") && !h.startsWith("list<") ? h + "?" : h;
    }

    static String elemHint(Type t) {
        String h = hintOf(t);
        return h.endsWith("?") ? h.substring(0, h.length() - 1) : h;
    }

    static String nativeOf(Type t) {
        Class<?> c = rawOf(t);
        if (t instanceof ParameterizedType) {
            StringBuilder b = new StringBuilder(c.getSimpleName()).append('<');
            Type[] args = ((ParameterizedType) t).getActualTypeArguments();
            for (int i = 0; i < args.length; i++) {
                b.append(i > 0 ? "," : "").append(args[i] instanceof Class ? ((Class<?>) args[i]).getSimpleName() : "?");
            }
            return b.append('>').toString();
        }
        return c.isPrimitive() ? c.getName() : c.getSimpleName();
    }

    static boolean supported(Type t) {
        Class<?> c = rawOf(t);
        if (c.isPrimitive() || c == String.class || c == CharSequence.class || c == Object.class || Number.class.isAssignableFrom(c)
            || c == Boolean.class || c == Character.class) {
            return true;
        }
        if (c.isArray()) {
            return supported(c.getComponentType());
        }
        if (Collection.class.isAssignableFrom(c) || c == Iterable.class || Map.class.isAssignableFrom(c)) {
            if (t instanceof ParameterizedType) {
                for (Type a : ((ParameterizedType) t).getActualTypeArguments()) {
                    if (!supported(a) && !(a instanceof java.lang.reflect.WildcardType)) {
                        return false;
                    }
                }
            }
            return true;
        }
        return false;
    }

    static final Pattern CALLBACK_TYPE = Pattern.compile("^java\\.util\\.function\\..*|java\\.lang\\.Runnable|java\\.util\\.concurrent\\.Callable|java\\.util\\.Comparator");

    // ---------- discovery ----------
    static String describeJava(Loaded l, Path unit, Path repo) throws Exception {
        String rel = relOf(unit, repo);
        String src = l.source;
        List<Method> ms = new ArrayList<>();
        for (Method m : l.cls.getDeclaredMethods()) {
            int mod = m.getModifiers();
            if (!Modifier.isPublic(mod) || !Modifier.isStatic(mod) || m.isSynthetic() || m.isBridge()) {
                continue;
            }
            String n = m.getName();
            if (n.startsWith("_") || n.startsWith("lambda$") || n.contains("$") || n.equals("main")) {
                continue;
            }
            ms.add(m);
        }
        Map<String, Integer> count = new LinkedHashMap<>();
        for (Method m : ms) {
            count.merge(m.getName(), 1, Integer::sum);
        }
        List<String> exports = new ArrayList<>();
        List<String[]> kept = new ArrayList<>();
        final Map<Method, Integer> at = new LinkedHashMap<>();
        for (Method m : ms) {
            Matcher dm = Pattern.compile("\\bstatic\\b[^;{=]*?\\b" + Pattern.quote(m.getName()) + "\\s*\\(").matcher(src);
            at.put(m, dm.find() ? dm.start() : Integer.MAX_VALUE);
        }
        ms.sort(Comparator.comparingInt((Method m) -> at.get(m)).thenComparing(Method::getName));
        for (Method m : ms) {
            String name = m.getName();
            int pos = at.get(m);
            String reason = null;
            if (count.get(name) > 1) {
                reason = "overloaded: only one method of a name is supported";
            } else if (m.isVarArgs()) {
                reason = "takes varargs";
            } else if (m.getTypeParameters().length > 0) {
                reason = "is generic";
            }
            for (Parameter p : m.getParameters()) {
                Class<?> pc = p.getType();
                if (reason == null && (CALLBACK_TYPE.matcher(pc.getName()).matches() || (pc.isInterface() && pc.getDeclaredMethods().length == 1 && pc.isAnnotationPresent(FunctionalInterface.class)))) {
                    reason = "takes a callback (" + p.getName() + ")";
                }
                if (reason == null && !supported(p.getParameterizedType())) {
                    reason = "parameter " + p.getName() + " has the unsupported type " + pc.getName();
                }
            }
            if (reason == null && m.getReturnType() != void.class && !supported(m.getGenericReturnType())) {
                reason = "returns the unsupported type " + m.getReturnType().getName();
            }
            String body = "";
            int bodyLine = 0;
            if (pos != Integer.MAX_VALUE) {
                int paren = src.indexOf('(', pos);
                int afterParams = matching(src, paren, '(', ')');
                int brace = src.indexOf('{', afterParams);
                int semi = src.indexOf(';', afterParams);
                if (brace >= 0 && (semi < 0 || brace < semi)) {
                    body = src.substring(brace, matching(src, brace, '{', '}'));
                }
                bodyLine = lineOf(src, pos);
            }
            if (reason == null && Pattern.compile("\\bSystem\\s*\\.\\s*(getenv|getProperty)\\b").matcher(body).find()) {
                reason = "reads the environment (System.getenv)";
            }
            if (reason != null) {
                kept.add(new String[] {name, reason});
                continue;
            }
            m.setAccessible(true);
            l.methods.put(name, m);
            StringBuilder e = new StringBuilder("{");
            e.append("\"name\":").append(encStr(name)).append(",\"owner\":\"\",\"file\":").append(encStr(rel)).append(",\"line\":").append(bodyLine);
            e.append(",\"params\":[");
            Parameter[] ps = m.getParameters();
            List<String> mutates = new ArrayList<>();
            for (int i = 0; i < ps.length; i++) {
                if (i > 0) {
                    e.append(',');
                }
                Type pt = ps[i].getParameterizedType();
                e.append("{\"name\":").append(encStr(ps[i].getName())).append(",\"hint\":").append(encStr(hintOf(pt)))
                    .append(",\"native\":").append(encStr(nativeOf(pt))).append(",\"optional\":false,\"default\":null,\"out\":false}");
                Class<?> pc = ps[i].getType();
                if ((pc.isArray() || List.class.isAssignableFrom(pc) || Map.class.isAssignableFrom(pc) || Set.class.isAssignableFrom(pc)) && !body.isEmpty()) {
                    String q = Pattern.quote(ps[i].getName());
                    if (Pattern.compile("\\b" + q + "\\s*\\[[^\\]]*\\]\\s*(?:[-+*/%&|^]|<<|>>>?)?=(?!=)").matcher(body).find()
                        || Pattern.compile("\\b" + q + "\\s*\\.\\s*(add|addAll|remove|removeIf|set|put|putAll|clear|sort|push|pop|poll|offer)\\s*\\(").matcher(body).find()
                        || Pattern.compile("(?:Arrays|Collections)\\s*\\.\\s*(?:sort|fill|reverse|shuffle|swap)\\s*\\(\\s*" + q + "\\b").matcher(body).find()) {
                        mutates.add(ps[i].getName());
                    }
                }
            }
            e.append("],\"returns_hint\":").append(encStr(m.getReturnType() == void.class ? "any" : hintOf(m.getGenericReturnType())));
            e.append(",\"throws\":[");
            List<String> throwsList = new ArrayList<>();
            Matcher tm = Pattern.compile("\\bthrow\\s+new\\s+([\\w.]+)\\s*\\(").matcher(body);
            while (tm.find()) {
                String type = qualify(l, tm.group(1));
                int ln = bodyLine + (int) body.substring(0, tm.start()).chars().filter(ch -> ch == '\n').count();
                throwsList.add("{\"type\":" + encStr(type) + ",\"line\":" + ln + "}");
            }
            e.append(String.join(",", throwsList)).append("],\"mutates\":[");
            Collections_sort(mutates);
            List<String> mq = new ArrayList<>();
            for (String mu : mutates) {
                mq.add(encStr(mu));
            }
            e.append(String.join(",", mq)).append("],\"prints\":").append(body.contains("System.out") ? "true" : "false").append(",\"async\":false}");
            exports.add(e.toString());
        }
        kept.sort(Comparator.comparing(k -> k[0]));
        List<String> keptJson = new ArrayList<>();
        for (String[] k : kept) {
            keptJson.add("{\"name\":" + encStr(k[0]) + ",\"reason\":" + encStr(k[1]) + "}");
        }
        return "{\"module_kind\":\"java\",\"exports\":[" + String.join(",", exports) + "],\"kept\":[" + String.join(",", keptJson) + "]}";
    }

    static void Collections_sort(List<String> l) {
        java.util.Collections.sort(l);
    }

    /** Turns a name used in a throw statement into the full class name that getClass().getName() gives. */
    static String qualify(Loaded l, String name) {
        if (name.indexOf('.') >= 0) {
            return name;
        }
        String pkg = packageOf(l.source);
        List<String> candidates = new ArrayList<>();
        Matcher im = Pattern.compile("(?m)^\\s*import\\s+([\\w.]+\\." + Pattern.quote(name) + ")\\s*;").matcher(l.source);
        while (im.find()) {
            candidates.add(im.group(1));
        }
        if (!pkg.isEmpty()) {
            candidates.add(pkg + "." + name);
        }
        candidates.add(name);
        for (String p : new String[] {"java.lang.", "java.util.", "java.io.", "java.time.", "java.util.concurrent.", "java.nio.file."}) {
            candidates.add(p + name);
        }
        for (String c : candidates) {
            try {
                Class.forName(c, false, l.loader);
                return c;
            } catch (ClassNotFoundException | LinkageError e) {
                // try the next candidate
            }
        }
        return name;
    }

    // ---------- Kotlin discovery ----------
    static String describeKotlin(Loaded l, Path unit, Path repo) throws Exception {
        String rel = relOf(unit, repo);
        String src = l.source;
        Map<String, Method> byName = new LinkedHashMap<>();
        Map<String, Integer> dup = new LinkedHashMap<>();
        for (Method m : l.cls.getDeclaredMethods()) {
            int mod = m.getModifiers();
            if (Modifier.isPublic(mod) && Modifier.isStatic(mod) && !m.isSynthetic() && !m.getName().contains("$")) {
                byName.put(m.getName(), m);
                dup.merge(m.getName(), 1, Integer::sum);
            }
        }
        List<String> exports = new ArrayList<>();
        List<String[]> kept = new ArrayList<>();
        Matcher fm = Pattern.compile("(?m)^(?:(public|internal|private|protected)\\s+)?(?:(suspend|inline|tailrec|operator|infix)\\s+)*fun\\s+(?:<[^>]+>\\s*)?(\\w+)\\s*\\(").matcher(src);
        while (fm.find()) {
            String vis = fm.group(1);
            String name = fm.group(3);
            if ("private".equals(vis) || "internal".equals(vis) || "protected".equals(vis) || name.startsWith("_")) {
                continue;
            }
            int open = fm.end() - 1;
            int close = matching(src, open, '(', ')');
            String params = src.substring(open + 1, close - 1);
            Matcher after = Pattern.compile("\\s*(?::\\s*([^={\\n]+?))?\\s*([={])").matcher(src);
            String retText = "Unit";
            int bodyStart = close;
            if (after.find(close) && after.start() == close) {
                if (after.group(1) != null) {
                    retText = after.group(1).trim();
                }
                bodyStart = after.start(2);
            }
            boolean block = bodyStart < src.length() && src.charAt(bodyStart) == '{';
            String body = block ? src.substring(bodyStart, matching(src, bodyStart, '{', '}')) : src.substring(bodyStart, Math.max(bodyStart, src.indexOf('\n', bodyStart)));
            Method m = byName.get(name);
            String reason = null;
            if (m == null) {
                reason = "not found in the compiled class " + l.cls.getName() + ": build the unit first (--build)";
            } else if (dup.get(name) > 1) {
                reason = "overloaded";
            }
            List<String[]> plist = new ArrayList<>(); // name, kotlin type, default
            for (String piece : splitTop(params)) {
                piece = piece.trim();
                if (piece.isEmpty()) {
                    continue;
                }
                Matcher pm = Pattern.compile("^(?:(?:vararg|noinline|crossinline)\\s+)?(\\w+)\\s*:\\s*([^=]+?)\\s*(?:=\\s*(.+))?$", Pattern.DOTALL).matcher(piece);
                if (!pm.matches()) {
                    reason = reason == null ? "has a parameter it cannot read: " + piece : reason;
                    continue;
                }
                if (piece.startsWith("vararg")) {
                    reason = reason == null ? "takes varargs" : reason;
                }
                String type = pm.group(2).trim();
                if (type.contains("->") || type.startsWith("(")) {
                    reason = reason == null ? "takes a callback (" + pm.group(1) + ")" : reason;
                }
                plist.add(new String[] {pm.group(1), type, pm.group(3) == null ? null : pm.group(3).trim()});
            }
            if (reason == null && Pattern.compile("\\bSystem\\s*\\.\\s*(getenv|getProperty)\\b").matcher(body).find()) {
                reason = "reads the environment (System.getenv)";
            }
            if (reason == null && (retText.startsWith("Sequence") || retText.startsWith("Flow") || Pattern.compile("\\byield\\b").matcher(body).find())) {
                reason = "returns a sequence";
            }
            if (reason == null && m.getParameterCount() < plist.size()) {
                reason = "the compiled method has fewer parameters than the source";
            }
            if (reason == null) {
                for (String[] p : plist) {
                    if (kotlinHint(p[1]).equals("function")) {
                        reason = "takes a callback (" + p[0] + ")";
                    }
                }
            }
            if (reason != null) {
                kept.add(new String[] {name, reason});
                continue;
            }
            l.methods.put(name, m);
            int line = lineOf(src, fm.start());
            StringBuilder e = new StringBuilder("{\"name\":" + encStr(name) + ",\"owner\":\"\",\"file\":" + encStr(rel) + ",\"line\":" + line + ",\"params\":[");
            for (int i = 0; i < plist.size(); i++) {
                String[] p = plist.get(i);
                String dflt = "null";
                String hint = kotlinHint(p[1]);
                if (p[2] != null) {
                    String lit = kotlinLiteral(p[2]);
                    if (lit != null) {
                        dflt = lit;
                    }
                }
                if (i > 0) {
                    e.append(',');
                }
                e.append("{\"name\":" + encStr(p[0]) + ",\"hint\":" + encStr(hint) + ",\"native\":" + encStr(p[1].replace("?", "")) + ",\"optional\":" + (p[2] != null) + ",\"default\":" + dflt + ",\"out\":false}");
            }
            e.append("],\"returns_hint\":" + encStr(kotlinHint(retText).equals("any") && retText.equals("Unit") ? "any" : kotlinHint(retText)) + ",\"throws\":[");
            List<String> th = new ArrayList<>();
            Matcher tm = Pattern.compile("\\bthrow\\s+([\\w.]+)\\s*\\(").matcher(body);
            while (tm.find()) {
                th.add("{\"type\":" + encStr(qualify(l, tm.group(1))) + ",\"line\":" + (line + (int) body.substring(0, tm.start()).chars().filter(ch -> ch == '\n').count()) + "}");
            }
            for (String[] kw : new String[][] {{"require|requireNotNull", "java.lang.IllegalArgumentException"}, {"check|checkNotNull|error", "java.lang.IllegalStateException"}}) {
                Matcher req = Pattern.compile("\\b(?:" + kw[0] + ")\\s*\\(").matcher(body);
                if (req.find()) {
                    th.add("{\"type\":\"" + kw[1] + "\",\"line\":" + (line + (int) body.substring(0, req.start()).chars().filter(ch -> ch == '\n').count()) + "}");
                }
            }
            e.append(String.join(",", th)).append("],\"mutates\":[],\"prints\":" + (body.contains("println(") || body.contains("print(")) + ",\"async\":false}");
            exports.add(e.toString());
        }
        List<String> keptJson = new ArrayList<>();
        kept.sort(Comparator.comparing(k -> k[0]));
        for (String[] k : kept) {
            keptJson.add("{\"name\":" + encStr(k[0]) + ",\"reason\":" + encStr(k[1]) + "}");
        }
        return "{\"module_kind\":\"kt\",\"exports\":[" + String.join(",", exports) + "],\"kept\":[" + String.join(",", keptJson) + "]}";
    }

    static List<String> splitTop(String s) {
        List<String> out = new ArrayList<>();
        int depth = 0;
        StringBuilder cur = new StringBuilder();
        for (char c : s.toCharArray()) {
            if (c == '(' || c == '<' || c == '[' || c == '{') {
                depth++;
            } else if (c == ')' || c == '>' || c == ']' || c == '}') {
                depth--;
            }
            if (c == ',' && depth == 0) {
                out.add(cur.toString());
                cur.setLength(0);
            } else {
                cur.append(c);
            }
        }
        out.add(cur.toString());
        return out;
    }

    static String kotlinHint(String type) {
        String t = type.trim();
        boolean nullable = t.endsWith("?");
        if (nullable) {
            t = t.substring(0, t.length() - 1).trim();
        }
        String h;
        Matcher g = Pattern.compile("^(?:List|MutableList|Collection|Iterable|Array|ArrayList)<(.+)>$").matcher(t);
        if (t.contains("->")) {
            return "function";
        } else if (g.matches()) {
            h = "list<" + kotlinHint(g.group(1)) + ">";
            return h;
        } else if (t.equals("IntArray") || t.equals("LongArray") || t.equals("ShortArray")) {
            return "list<int>";
        } else if (t.equals("DoubleArray") || t.equals("FloatArray")) {
            return "list<float>";
        } else if (t.equals("ByteArray")) {
            h = "bytes";
        } else if (t.matches("Int|Long|Short|Byte")) {
            h = "int";
        } else if (t.matches("Double|Float")) {
            h = "float";
        } else if (t.equals("Boolean")) {
            h = "bool";
        } else if (t.matches("String|CharSequence|Char")) {
            h = "string";
        } else if (t.matches("Map<.*>|MutableMap<.*>|HashMap<.*>")) {
            h = "dict";
        } else if (t.matches("Set<.*>|MutableSet<.*>")) {
            h = "set";
        } else {
            return "any";
        }
        return nullable ? h + "?" : h;
    }

    static String kotlinLiteral(String text) {
        String t = text.trim();
        try {
            if (t.matches("-?\\d+")) {
                return t;
            }
            if (t.matches("-?\\d+[lL]")) {
                return t.substring(0, t.length() - 1);
            }
            if (t.matches("-?\\d*\\.\\d+([eE][-+]?\\d+)?[fF]?")) {
                return encFloat(Double.parseDouble(t.replaceAll("[fF]$", "")));
            }
            if (t.equals("true") || t.equals("false") || t.equals("null")) {
                return t;
            }
            if (t.length() >= 2 && t.startsWith("\"") && t.endsWith("\"") && t.indexOf('$') < 0 && t.indexOf('\\') < 0) {
                return encStr(t.substring(1, t.length() - 1));
            }
        } catch (Unencodable e) {
            return null;
        }
        return null;
    }

    static String describe(Loaded l) throws Exception {
        return l.kotlin ? describeKotlin(l, l.unit, l.repo) : describeJava(l, l.unit, l.repo);
    }

    // ---------- scan ----------
    static String scanOne(Path repo, String rel) throws Exception {
        Path path = repo.resolve(rel);
        String src = stripBlock(new String(Files.readAllBytes(path), StandardCharsets.UTF_8));
        TreeSet<String> local = new TreeSet<>();
        TreeSet<String> external = new TreeSet<>();
        Matcher im = Pattern.compile("(?m)^\\s*import\\s+(?:static\\s+)?([\\w.]+?)(?:\\.\\*)?\\s*;?\\s*$").matcher(src);
        List<Path> roots = sourceRoots(repo);
        while (im.find()) {
            String name = im.group(1);
            String p = name.replace('.', '/');
            boolean found = false;
            for (Path root : roots) {
                for (String ext : new String[] {".java", ".kt"}) {
                    String cand = p;
                    while (!found && !cand.isEmpty()) {
                        Path f = root.resolve(cand + ext);
                        if (Files.isRegularFile(f) && f.startsWith(repo)) {
                            String r = relOf(f, repo);
                            if (!r.equals(rel)) {
                                local.add(r);
                            }
                            found = true;
                        }
                        int cut = cand.lastIndexOf('/');
                        cand = cut < 0 ? "" : cand.substring(0, cut);
                    }
                }
            }
            if (!found && !name.matches("^(java|javax|jdk|sun|kotlin|kotlinx)\\..*")) {
                String[] seg = name.split("\\.");
                external.add(seg.length > 1 ? seg[0] + "." + seg[1] : seg[0]);
            }
        }
        TreeSet<String> risks = new TreeSet<>();
        String[][] rk = {
            {"filesystem", "java\\.io\\.File|java\\.nio\\.file|\\bFiles\\.|FileReader|FileWriter"},
            {"network", "java\\.net\\.|HttpClient|HttpURLConnection|\\bSocket\\b"},
            {"subprocess", "ProcessBuilder|Runtime\\.getRuntime\\(\\)\\.exec"},
            {"randomness", "\\bRandom\\b|Math\\.random|ThreadLocalRandom|UUID\\.randomUUID|SecureRandom"},
            {"clock", "System\\.currentTimeMillis|System\\.nanoTime|Instant\\.now|LocalDate(?:Time)?\\.now|new Date\\(|Clock\\."},
        };
        for (String[] r : rk) {
            if (Pattern.compile(r[1]).matcher(src).find()) {
                risks.add(r[0]);
            }
        }
        Matcher env = Pattern.compile("System\\.getenv|System\\.getProperty").matcher(src);
        int envReads = 0;
        while (env.find()) {
            envReads++;
        }
        if (envReads > 0) {
            risks.add("environment");
        }
        boolean regex = Pattern.compile("java\\.util\\.regex|Pattern\\.|\\.matches\\(|\\.replaceAll\\(|\\.split\\(|Regex\\(").matcher(src).find();
        StringBuilder b = new StringBuilder("{\"unit\":" + encStr(rel) + ",\"size\":" + src.length() + ",\"lines\":" + (src.split("\n", -1).length)
            + ",\"imports\":{\"local\":" + jsonList(local) + ",\"external\":" + jsonList(external) + "},\"regex\":" + regex
            + ",\"env_reads\":" + envReads + ",\"risks\":" + jsonList(risks) + "}");
        return b.toString();
    }

    static String jsonList(Collection<String> items) throws Unencodable {
        List<String> q = new ArrayList<>();
        for (String s : items) {
            q.add(encStr(s));
        }
        return "[" + String.join(",", q) + "]";
    }

    // ---------- execution ----------
    static String[] execute(Loaded l, String name, List<Object> raw) throws Drop {
        Method m = l.methods.get(name);
        if (m == null) {
            throw new Drop(name + " is not an exported function");
        }
        Type[] types = m.getGenericParameterTypes();
        if (raw.size() > types.length) {
            throw new Drop("too many arguments");
        }
        Object[] args = new Object[types.length];
        for (int i = 0; i < types.length; i++) {
            if (i >= raw.size()) {
                throw new Drop("missing argument " + i);
            }
            args[i] = convert(decode(raw.get(i)), types[i]);
        }
        ByteArrayOutputStream buf = new ByteArrayOutputStream();
        PrintStream oldOut = System.out;
        System.setOut(new PrintStream(buf, true, StandardCharsets.UTF_8));
        Object result = null;
        Throwable thrown = null;
        try {
            result = m.invoke(null, args);
        } catch (InvocationTargetException e) {
            thrown = e.getCause();
            if (thrown instanceof NoClassDefFoundError || thrown instanceof ClassNotFoundException) {
                // A missing class is the environment, not what the original does: never record it as an outcome.
                throw new IllegalStateException(name + " could not run, a class it needs is missing from the class path: " + thrown
                    + " (for Kotlin, set KOTLIN_HOME or add kotlin-stdlib.jar to GO_ANYTHING_CLASSPATH)");
            }
        } catch (IllegalAccessException e) {
            throw new Drop("cannot call " + name + ": " + e.getMessage());
        } finally {
            System.out.flush();
            System.setOut(oldOut);
        }
        String after;
        try {
            List<String> parts = new ArrayList<>();
            for (Object a : args) {
                parts.add(encode(a));
            }
            after = String.join(",", parts);
        } catch (Unencodable e) {
            throw new Drop("arguments after the call: " + e.getMessage());
        }
        String res;
        try {
            if (thrown != null) {
                String msg = thrown.getMessage() == null ? "" : thrown.getMessage();
                res = "{\"err\":{\"type\":" + encStr(thrown.getClass().getName()) + ",\"message\":" + encStr(msg) + "}}";
            } else {
                res = "{\"ok\":" + encode(m.getReturnType() == void.class ? null : result) + "}";
            }
        } catch (Unencodable e) {
            throw new Drop("result: " + e.getMessage());
        }
        String out = new String(buf.toByteArray(), StandardCharsets.UTF_8);
        if (out.indexOf('�') >= 0) {
            throw new Drop("stdout is not valid UTF-8");
        }
        return new String[] {res, after, out};
    }

    @SuppressWarnings("unchecked")
    static void cmdRecord(Loaded l, String inFile, String outFile) throws Exception {
        describe(l);
        List<String> lines = new ArrayList<>();
        for (String line : Files.readAllLines(Paths.get(inFile), StandardCharsets.UTF_8)) {
            if (line.trim().isEmpty()) {
                continue;
            }
            Map<String, Object> req = (Map<String, Object>) Json.parse(line);
            try {
                String[] r = execute(l, (String) req.get("fn"), (List<Object>) req.get("args"));
                lines.add("{\"result\":" + r[0] + ",\"args_after\":[" + r[1] + "],\"stdout\":" + encStr(r[2]) + "}");
            } catch (Drop | Unencodable d) {
                lines.add("{\"drop\":" + encStr(d.getMessage()) + "}");
            }
        }
        StringBuilder out = new StringBuilder();
        for (String s : lines) {
            out.append(s).append('\n');
        }
        Files.write(Paths.get(outFile), out.toString().getBytes(StandardCharsets.UTF_8));
    }

    static void write(String s) {
        real.print(s + "\n");
        real.flush();
    }

    @SuppressWarnings("unchecked")
    static void cmdServe(Loaded l) throws Exception {
        describe(l);
        java.io.BufferedReader in = new java.io.BufferedReader(new java.io.InputStreamReader(System.in, StandardCharsets.UTF_8));
        String line;
        while ((line = in.readLine()) != null) {
            if (line.trim().isEmpty()) {
                continue;
            }
            Map<String, Object> req;
            try {
                req = (Map<String, Object>) Json.parse(line);
            } catch (RuntimeException e) {
                write("{\"id\":null,\"result\":{\"err\":{\"type\":\"BadRequest\",\"message\":" + encStr(String.valueOf(e.getMessage())) + "}},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
                continue;
            }
            Object idv = req.get("id");
            String id = idv == null ? "null" : idv.toString();
            if ("__exports".equals(req.get("fn"))) {
                List<String> names = new ArrayList<>(l.methods.keySet());
                java.util.Collections.sort(names);
                write("{\"id\":" + id + ",\"result\":{\"ok\":" + encode(names) + "},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
                continue;
            }
            try {
                List<Object> args = req.get("args") == null ? new ArrayList<>() : (List<Object>) req.get("args");
                String[] r = execute(l, (String) req.get("fn"), args);
                write("{\"id\":" + id + ",\"result\":" + r[0] + ",\"panic\":\"\",\"args_after\":[" + r[1] + "],\"stdout\":" + encStr(r[2]) + "}");
            } catch (Drop | Unencodable d) {
                write("{\"id\":" + id + ",\"result\":{\"err\":{\"type\":\"Unencodable\",\"message\":" + encStr(d.getMessage()) + "}},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
            }
        }
    }

    @SuppressWarnings("unchecked")
    static void cmdBench(Loaded l, String casesFile, int passes) throws Exception {
        describe(l);
        Class<?> shim = Class.forName("goanything.GoAnything", true, l.loader);
        Method callGo = shim.getMethod("callGo", String.class, Object[].class);
        List<Object[]> calls = new ArrayList<>();
        for (String line : Files.readAllLines(Paths.get(casesFile), StandardCharsets.UTF_8)) {
            if (line.trim().isEmpty()) {
                continue;
            }
            Map<String, Object> c = (Map<String, Object>) Json.parse(line);
            if (l.methods.containsKey(c.get("fn"))) {
                calls.add(new Object[] {c.get("fn"), c.get("args")});
            }
        }
        long a = 0;
        long b = 0;
        for (int round = -1; round < passes; round++) {
            long ta = timed(l, calls, null);
            long tb = timed(l, calls, callGo);
            if (round >= 0) {
                a += ta;
                b += tb;
            }
        }
        write("{\"calls\":" + calls.size() + ",\"passes\":" + passes + ",\"original_ns\":" + a + ",\"shim_ns\":" + b + "}");
    }

    @SuppressWarnings("unchecked")
    static long timed(Loaded l, List<Object[]> calls, Method callGo) {
        List<Object[]> sets = new ArrayList<>();
        for (Object[] c : calls) {
            Method m = l.methods.get((String) c[0]);
            Type[] types = m.getGenericParameterTypes();
            List<Object> raw = (List<Object>) c[1];
            Object[] args = new Object[types.length];
            try {
                for (int i = 0; i < types.length; i++) {
                    args[i] = convert(decode(raw.get(i)), types[i]);
                }
            } catch (Drop d) {
                args = null;
            }
            sets.add(args);
        }
        PrintStream old = System.out;
        System.setOut(new PrintStream(new ByteArrayOutputStream()));
        long t0 = System.nanoTime();
        try {
            for (int i = 0; i < calls.size(); i++) {
                Object[] args = sets.get(i);
                if (args == null) {
                    continue;
                }
                try {
                    if (callGo == null) {
                        l.methods.get((String) calls.get(i)[0]).invoke(null, args);
                    } else {
                        callGo.invoke(null, calls.get(i)[0], args);
                    }
                } catch (Throwable e) {
                    // an error is an outcome too
                }
            }
        } finally {
            long t1 = System.nanoTime();
            System.setOut(old);
            return t1 - t0;
        }
    }

    public static void main(String[] argv) throws Exception {
        real = new PrintStream(new FileOutputStream(FileDescriptor.out), false, StandardCharsets.UTF_8);
        System.setOut(System.err);
        if (argv.length == 0) {
            System.err.println("usage: Driver.java exports|record|serve|bench|scan ...");
            System.exit(2);
        }
        String cmd = argv[0];
        String repoEnv = System.getenv("GO_ANYTHING_REPO");
        Path repo = Paths.get(repoEnv != null && !repoEnv.isEmpty() ? repoEnv : (cmd.equals("exports") && argv.length > 2 ? argv[2] : System.getProperty("user.dir"))).toAbsolutePath().normalize();
        switch (cmd) {
            case "exports": {
                Path unit = Paths.get(argv[1]).toAbsolutePath().normalize();
                write(describe(load(unit, repo, null)));
                break;
            }
            case "record":
                cmdRecord(load(Paths.get(argv[1]).toAbsolutePath().normalize(), repo, null), argv[2], argv[3]);
                break;
            case "serve":
                cmdServe(load(Paths.get(argv[1]).toAbsolutePath().normalize(), repo, null));
                break;
            case "bench":
                cmdBench(load(Paths.get(argv[1]).toAbsolutePath().normalize(), repo, Paths.get(argv[3]).toAbsolutePath().normalize()), argv[2],
                    Math.max(1, argv.length > 4 ? Integer.parseInt(argv[4]) : 3));
                break;
            case "scan": {
                Path r = Paths.get(argv[1]).toAbsolutePath().normalize();
                List<String> result = new ArrayList<>();
                java.io.BufferedReader in = new java.io.BufferedReader(new java.io.InputStreamReader(System.in, StandardCharsets.UTF_8));
                String rel;
                while ((rel = in.readLine()) != null) {
                    rel = rel.trim();
                    if (rel.isEmpty()) {
                        continue;
                    }
                    String entry;
                    try {
                        String scan = scanOne(r, rel);
                        String exp = "{\"exports\":[],\"kept\":[],\"module_kind\":\"\"}";
                        String err = "";
                        try {
                            exp = describe(load(r.resolve(rel), r, null));
                        } catch (Throwable e) {
                            err = String.valueOf(e.getMessage()).split("\n")[0];
                        }
                        Map<String, Object> ex = (Map<String, Object>) Json.parse(exp);
                        entry = scan.substring(0, scan.length() - 1) + ",\"error\":" + encStr(err) + ",\"module_kind\":" + encStr(String.valueOf(ex.get("module_kind") == null ? "" : ex.get("module_kind")))
                            + ",\"exports\":" + encode(ex.get("exports") == null ? new ArrayList<>() : ex.get("exports")) + ",\"kept\":" + encode(ex.get("kept") == null ? new ArrayList<>() : ex.get("kept")) + "}";
                    } catch (Exception e) {
                        entry = "{\"unit\":" + encStr(rel) + ",\"error\":" + encStr(String.valueOf(e.getMessage()).split("\n")[0]) + ",\"exports\":[],\"kept\":[],\"module_kind\":\"\",\"imports\":{\"local\":[],\"external\":[]},\"risks\":[]}";
                    }
                    result.add(entry);
                }
                write("[" + String.join(",", result) + "]");
                break;
            }
            default:
                System.err.println("unknown subcommand " + cmd);
                System.exit(2);
        }
        System.exit(0);
    }
}
