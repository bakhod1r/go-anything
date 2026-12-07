// go-anything shim for Java and Kotlin.
//
// `go-anything enable` copies this file to go/<unit>/bindings/goanything/GoAnything.java
// and inserts a guard at the entry of each exported method. Add go/<unit>/bindings
// to the source path of your build (javac -sourcepath, a Gradle or Maven source
// root). Do not edit the copy: run `go-anything enable` again to refresh it.
//
// GO_ANYTHING_MODE        go (default), shadow or original
// GO_ANYTHING_UNIT_<U>    the same, for one unit (U is the unit directory name in capitals)
// GO_ANYTHING_TRACE=1     log every call to stderr
// GO_ANYTHING_SYNC=spawn  start the worker for every call instead of keeping one
package goanything;

import java.io.BufferedReader;
import java.io.File;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStreamWriter;
import java.io.Writer;
import java.lang.reflect.Array;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.math.BigInteger;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.nio.file.StandardOpenOption;
import java.util.ArrayList;
import java.util.Base64;
import java.util.Collection;
import java.util.IdentityHashMap;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

public final class GoAnything {
    private GoAnything() {
    }

    static final String UNIT = "__GA_UNIT__";
    static final String UNIT_DIR = "__GA_UNIT_DIR__";

    private static final ThreadLocal<Boolean> IN_SHADOW = ThreadLocal.withInitial(() -> Boolean.FALSE);
    private static final Map<String, Integer> LOGGED = new LinkedHashMap<>();
    private static Process proc;
    private static BufferedReader reader;
    private static Writer writer;
    private static long nextId;

    /** Thrown for faults of the bridge itself, never for the original's own exceptions. */
    public static final class GoAnythingError extends RuntimeException {
        private static final long serialVersionUID = 1L;

        GoAnythingError(String m) {
            super("go-anything: " + m + " (set GO_ANYTHING_MODE=original to bypass the Go port)");
        }
    }

    private static final class Unencodable extends Exception {
        private static final long serialVersionUID = 1L;

        Unencodable(String m) {
            super(m);
        }
    }

    // ---------- mode ----------
    private static String mode() {
        String per = System.getenv("GO_ANYTHING_UNIT_" + UNIT.toUpperCase().replaceAll("[^A-Z0-9]", "_"));
        String m = per != null && !per.isEmpty() ? per : System.getenv("GO_ANYTHING_MODE");
        m = m == null || m.isEmpty() ? "go" : m.toLowerCase();
        if (!m.equals("go") && !m.equals("shadow") && !m.equals("original")) {
            throw new GoAnythingError("unknown mode \"" + m + "\" (use go, shadow or original)");
        }
        return m;
    }

    private static void trace(String fn, String via) {
        if (System.getenv("GO_ANYTHING_TRACE") != null) {
            System.err.println("go-anything: " + UNIT + "." + fn + " -> " + via);
        }
    }

    /** takes says whether the guard at the entry of method fn hands the call to the shim. */
    public static boolean takes(String fn) {
        if (IN_SHADOW.get()) {
            return false; // the shim is running the original body itself
        }
        String m = mode();
        trace(fn, m);
        return !m.equals("original");
    }

    @SuppressWarnings("unchecked")
    private static <E extends Throwable> void sneaky(Throwable t) throws E {
        throw (E) t;
    }

    /** call runs one exported method through Go (or both, in shadow mode) and returns its result as ret. */
    public static Object call(Class<?> owner, String fn, Class<?>[] types, Class<?> ret, Object... args) {
        if (mode().equals("shadow")) {
            return shadow(owner, fn, types, ret, args);
        }
        try {
            return viaGo(fn, ret, args);
        } catch (Throwable t) {
            GoAnything.<RuntimeException>sneaky(t);
            return null;
        }
    }

    /** callGo always runs the Go port; bench uses it to time the bridge. */
    public static Object callGo(String fn, Object[] args) throws Throwable {
        return viaGo(fn, null, args);
    }

    private static Object viaGo(String fn, Class<?> ret, Object[] args) throws Throwable {
        List<String> encoded = new ArrayList<>();
        try {
            for (Object a : args) {
                encoded.add(encode(a, new IdentityHashMap<>()));
            }
        } catch (Unencodable e) {
            throw new GoAnythingError(fn + ": " + e.getMessage());
        }
        Map<String, Object> resp = goOutcome(fn, encoded);
        Object out = resp.get("stdout");
        if (out instanceof String && !((String) out).isEmpty()) {
            System.out.print((String) out);
        }
        Object result = resp.get("result");
        @SuppressWarnings("unchecked")
        Map<String, Object> r = (Map<String, Object>) result;
        if (r.get("err") != null) {
            @SuppressWarnings("unchecked")
            Map<String, Object> err = (Map<String, Object>) r.get("err");
            throw makeError((String) err.get("type"), (String) err.get("message"));
        }
        Object v = decode(r.get("ok"));
        return ret == null || ret == void.class ? v : convert(v, ret);
    }

    private static Throwable makeError(String type, String message) {
        try {
            Class<?> c = Class.forName(type);
            if (Throwable.class.isAssignableFrom(c)) {
                return (Throwable) c.getConstructor(String.class).newInstance(message);
            }
        } catch (ReflectiveOperationException | LinkageError e) {
            // fall through to a plain exception that names the type
        }
        return new RuntimeException(type + ": " + message);
    }

    // ---------- shadow mode ----------
    private static Object shadow(Class<?> owner, String fn, Class<?>[] types, Class<?> ret, Object[] args) {
        List<String> encoded = new ArrayList<>();
        try {
            for (Object a : args) {
                encoded.add(encode(a, new IdentityHashMap<>()));
            }
        } catch (Unencodable e) {
            encoded = null;
        }
        Object result = null;
        Throwable thrown = null;
        IN_SHADOW.set(Boolean.TRUE);
        try {
            Method m = owner.getDeclaredMethod(fn, types);
            m.setAccessible(true);
            result = m.invoke(null, args);
        } catch (InvocationTargetException e) {
            thrown = e.getCause();
        } catch (ReflectiveOperationException e) {
            thrown = new GoAnythingError("cannot run the original " + fn + ": " + e);
        } finally {
            IN_SHADOW.set(Boolean.FALSE);
        }
        if (encoded != null) {
            String origKey = key(result, thrown == null ? null : thrown.getClass().getName());
            try {
                Map<String, Object> resp = goOutcome(fn, encoded);
                @SuppressWarnings("unchecked")
                Map<String, Object> r = (Map<String, Object>) resp.get("result");
                @SuppressWarnings("unchecked")
                Map<String, Object> err = (Map<String, Object>) r.get("err");
                String goKey = err != null ? key(null, (String) err.get("type")) : key(convertQuiet(decode(r.get("ok")), ret), null);
                int n = LOGGED.merge(fn, 1, Integer::sum);
                if (!origKey.equals(goKey)) {
                    List<String> argList = new ArrayList<>(encoded);
                    log("{\"v\":1,\"unit\":" + quote(UNIT) + ",\"fn\":" + quote(fn) + ",\"match\":false,\"args\":[" + String.join(",", argList) + "],\"original\":" + quote(origKey) + ",\"go\":" + quote(goKey) + "}");
                } else if (n <= 20) {
                    log("{\"v\":1,\"unit\":" + quote(UNIT) + ",\"fn\":" + quote(fn) + ",\"match\":true}");
                }
            } catch (Throwable e) {
                log("{\"v\":1,\"unit\":" + quote(UNIT) + ",\"fn\":" + quote(fn) + ",\"match\":false,\"error\":" + quote(String.valueOf(e.getMessage())) + "}");
            }
        }
        if (thrown != null) {
            GoAnything.<RuntimeException>sneaky(thrown);
        }
        return result;
    }

    private static Object convertQuiet(Object v, Class<?> ret) {
        try {
            return ret == null || ret == void.class ? v : convert(v, ret);
        } catch (RuntimeException e) {
            return v;
        }
    }

    private static String key(Object ok, String errType) {
        if (errType != null) {
            return "err:" + errType;
        }
        try {
            return "ok:" + encode(ok, new IdentityHashMap<>());
        } catch (Unencodable e) {
            return "ok:unencodable";
        }
    }

    private static String quote(String s) {
        try {
            return encStr(s);
        } catch (Unencodable e) {
            return "\"\"";
        }
    }

    private static void log(String line) {
        try {
            Path dir = Paths.get(UNIT_DIR, ".go-anything");
            Files.createDirectories(dir);
            Files.write(dir.resolve("shadow.jsonl"), (line + "\n").getBytes(StandardCharsets.UTF_8), StandardOpenOption.CREATE, StandardOpenOption.APPEND);
        } catch (IOException e) {
            // shadow logging must never break the caller
        }
    }

    // ---------- the worker ----------
    private static String worker() {
        String env = System.getenv("GO_ANYTHING_WORKER");
        if (env != null && !env.isEmpty()) {
            return env;
        }
        return Paths.get(UNIT_DIR).getParent().resolve("bin").resolve(UNIT + "-worker").toString();
    }

    private static synchronized void startWorker() throws IOException {
        ProcessBuilder pb = new ProcessBuilder(worker());
        pb.directory(new File(UNIT_DIR));
        pb.redirectError(ProcessBuilder.Redirect.INHERIT);
        proc = pb.start();
        reader = new BufferedReader(new InputStreamReader(proc.getInputStream(), StandardCharsets.UTF_8));
        writer = new OutputStreamWriter(proc.getOutputStream(), StandardCharsets.UTF_8);
        Runtime.getRuntime().addShutdownHook(new Thread(GoAnything::stopWorker));
    }

    private static synchronized void stopWorker() {
        if (proc == null) {
            return;
        }
        try {
            writer.close();
            proc.waitFor(2, java.util.concurrent.TimeUnit.SECONDS);
        } catch (IOException | InterruptedException e) {
            proc.destroyForcibly();
        }
        proc = null;
    }

    @SuppressWarnings("unchecked")
    private static synchronized Map<String, Object> goOutcome(String fn, List<String> encoded) {
        if (!new File(worker()).exists()) {
            throw new GoAnythingError("the Go worker " + worker() + " is missing; run `go-anything build go/" + UNIT + "`");
        }
        try {
            boolean spawn = "spawn".equals(System.getenv("GO_ANYTHING_SYNC"));
            if (spawn) {
                stopWorker();
            }
            if (proc == null) {
                startWorker();
            }
            nextId++;
            writer.write("{\"id\":" + nextId + ",\"fn\":" + quote(fn) + ",\"args\":[" + String.join(",", encoded) + "]}\n");
            writer.flush();
            String answer = reader.readLine();
            if (spawn) {
                stopWorker();
            }
            if (answer == null || answer.trim().isEmpty()) {
                throw new GoAnythingError("the Go worker gave no answer");
            }
            Map<String, Object> resp = (Map<String, Object>) parse(answer);
            Object panic = resp.get("panic");
            if (panic instanceof String && !((String) panic).isEmpty()) {
                throw new GoAnythingError("the Go port panicked in " + fn + ": " + panic);
            }
            return resp;
        } catch (IOException e) {
            throw new GoAnythingError("cannot talk to the Go worker: " + e.getMessage());
        }
    }

    // ---------- JSON ----------
    private static int pos;
    private static String src;

    private static synchronized Object parse(String text) {
        src = text;
        pos = 0;
        Object v = value();
        return v;
    }

    private static void skip() {
        while (pos < src.length() && Character.isWhitespace(src.charAt(pos))) {
            pos++;
        }
    }

    private static Object value() {
        skip();
        char c = src.charAt(pos);
        if (c == '{') {
            pos++;
            Map<String, Object> m = new LinkedHashMap<>();
            skip();
            if (src.charAt(pos) == '}') {
                pos++;
                return m;
            }
            while (true) {
                skip();
                String k = str();
                skip();
                pos++; // the colon
                m.put(k, value());
                skip();
                if (src.charAt(pos++) == '}') {
                    return m;
                }
            }
        }
        if (c == '[') {
            pos++;
            List<Object> l = new ArrayList<>();
            skip();
            if (src.charAt(pos) == ']') {
                pos++;
                return l;
            }
            while (true) {
                l.add(value());
                skip();
                if (src.charAt(pos++) == ']') {
                    return l;
                }
            }
        }
        if (c == '"') {
            return str();
        }
        if (src.startsWith("true", pos)) {
            pos += 4;
            return Boolean.TRUE;
        }
        if (src.startsWith("false", pos)) {
            pos += 5;
            return Boolean.FALSE;
        }
        if (src.startsWith("null", pos)) {
            pos += 4;
            return null;
        }
        int start = pos;
        boolean fp = false;
        while (pos < src.length() && "+-0123456789.eE".indexOf(src.charAt(pos)) >= 0) {
            fp |= ".eE".indexOf(src.charAt(pos)) >= 0;
            pos++;
        }
        String num = src.substring(start, pos);
        if (fp) {
            return Double.valueOf(num);
        }
        BigInteger b = new BigInteger(num);
        return b.bitLength() < 64 ? (Object) Long.valueOf(b.longValue()) : b;
    }

    private static String str() {
        pos++; // the opening quote
        StringBuilder b = new StringBuilder();
        while (true) {
            char c = src.charAt(pos++);
            if (c == '"') {
                return b.toString();
            }
            if (c != '\\') {
                b.append(c);
                continue;
            }
            char e = src.charAt(pos++);
            switch (e) {
                case 'n': b.append('\n'); break;
                case 't': b.append('\t'); break;
                case 'r': b.append('\r'); break;
                case 'b': b.append('\b'); break;
                case 'f': b.append('\f'); break;
                case 'u':
                    b.append((char) Integer.parseInt(src.substring(pos, pos + 4), 16));
                    pos += 4;
                    break;
                default: b.append(e);
            }
        }
    }

    // ---------- tagged values ----------
    private static String encStr(String s) throws Unencodable {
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

    private static String encFloat(double d) {
        if (Double.isNaN(d)) {
            return "{\"$t\":\"nan\"}";
        }
        if (Double.isInfinite(d)) {
            return d > 0 ? "{\"$t\":\"inf\"}" : "{\"$t\":\"-inf\"}";
        }
        if (d == 0.0 && 1.0 / d < 0) {
            return "{\"$t\":\"-0\"}";
        }
        String r = Double.toString(d);
        if (r.indexOf('E') >= 0) {
            r = r.replace("E", "e");
            if (r.indexOf('.') < 0) {
                r = r.replace("e", ".0e");
            }
            r = r.replaceFirst("e(\\d)", "e+$1");
        }
        return r;
    }

    private static String encode(Object v, IdentityHashMap<Object, Boolean> stack) throws Unencodable {
        if (v == null) {
            return "null";
        }
        if (v instanceof Boolean || v instanceof Byte || v instanceof Short || v instanceof Integer || v instanceof Long) {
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
        if (v instanceof CharSequence || v instanceof Character) {
            return encStr(v.toString());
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
                for (int i = 0, n = Array.getLength(v); i < n; i++) {
                    parts.add(encode(Array.get(v, i), stack));
                }
                return "[" + String.join(",", parts) + "]";
            }
            if (v instanceof Set) {
                for (Object x : (Set<?>) v) {
                    parts.add(encode(x, stack));
                }
                java.util.Collections.sort(parts);
                return "{\"$t\":\"set\",\"items\":[" + String.join(",", parts) + "],\"ordered\":false}";
            }
            if (v instanceof Iterable) {
                for (Object x : (Iterable<?>) v) {
                    parts.add(encode(x, stack));
                }
                return "[" + String.join(",", parts) + "]";
            }
            if (v instanceof Map) {
                for (Map.Entry<?, ?> e : ((Map<?, ?>) v).entrySet()) {
                    if (!(e.getKey() instanceof String)) {
                        throw new Unencodable("maps with non-string keys cannot be sent to the Go port");
                    }
                    parts.add(encStr((String) e.getKey()) + ":" + encode(e.getValue(), stack));
                }
                return "{" + String.join(",", parts) + "}";
            }
        } finally {
            stack.remove(v);
        }
        throw new Unencodable(v.getClass().getName() + " values cannot be sent to the Go port");
    }

    @SuppressWarnings("unchecked")
    private static Object decode(Object j) {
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
                switch ((String) m.get("$t")) {
                    case "nan": return Double.NaN;
                    case "inf": return Double.POSITIVE_INFINITY;
                    case "-inf": return Double.NEGATIVE_INFINITY;
                    case "-0": return -0.0;
                    case "undefined": return null;
                    case "int":
                    case "bigint": {
                        BigInteger b = new BigInteger((String) m.get("v"));
                        return b.bitLength() < 64 ? (Object) Long.valueOf(b.longValue()) : b;
                    }
                    case "bytes": return Base64.getDecoder().decode((String) m.get("b64"));
                    case "tuple": return decode(m.get("items"));
                    case "set": return new LinkedHashSet<>((List<Object>) decode(m.get("items")));
                    default: throw new GoAnythingError("the Go port returned a value of kind " + m.get("$t") + " that Java cannot take");
                }
            }
            Map<String, Object> out = new LinkedHashMap<>();
            for (Map.Entry<String, Object> e : m.entrySet()) {
                out.put(e.getKey(), decode(e.getValue()));
            }
            return out;
        }
        return j;
    }

    /** convert turns a decoded value into the declared return type of the method. */
    @SuppressWarnings("unchecked")
    private static Object convert(Object v, Class<?> c) {
        if (v == null) {
            if (c.isPrimitive()) {
                throw new GoAnythingError("the Go port returned null for a " + c.getName() + " method");
            }
            return null;
        }
        if (c == int.class || c == Integer.class) {
            return (int) (long) (Long) v;
        }
        if (c == long.class || c == Long.class) {
            return (Long) v;
        }
        if (c == short.class || c == Short.class) {
            return (short) (long) (Long) v;
        }
        if (c == byte.class || c == Byte.class) {
            return (byte) (long) (Long) v;
        }
        if (c == double.class || c == Double.class) {
            return v instanceof Long ? (Object) (double) (Long) v : v;
        }
        if (c == float.class || c == Float.class) {
            return (float) (double) (v instanceof Long ? (double) (Long) v : (Double) v);
        }
        if (c == char.class || c == Character.class) {
            return ((String) v).charAt(0);
        }
        if (c.isArray() && v instanceof List) {
            List<Object> l = (List<Object>) v;
            Object arr = Array.newInstance(c.getComponentType(), l.size());
            for (int i = 0; i < l.size(); i++) {
                Array.set(arr, i, convert(l.get(i), c.getComponentType()));
            }
            return arr;
        }
        return v;
    }
}
