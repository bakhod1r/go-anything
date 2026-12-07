// go-anything shim for C#.
//
// `go-anything enable` copies this file to go/<unit>/bindings/GoAnything.cs and
// inserts a guard at the entry of each exported method. Make sure your project
// compiles it (the default globbing does when the project file is at the repo
// root). Do not edit the copy: run `go-anything enable` again to refresh it.
// It has been written without a .NET SDK at hand and has not been run.
//
// GO_ANYTHING_MODE        go (default), shadow or original
// GO_ANYTHING_UNIT_<U>    the same, for one unit (U is the unit directory name in capitals)
// GO_ANYTHING_TRACE=1     log every call to stderr
// GO_ANYTHING_SYNC=spawn  start the worker for every call instead of keeping one
using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Numerics;
using System.Reflection;
using System.Text;
using System.Text.Json;

public sealed class GoAnythingError : Exception
{
    public GoAnythingError(string m) : base("go-anything: " + m + " (set GO_ANYTHING_MODE=original to bypass the Go port)") { }
}

public static class GoAnything
{
    private const string Unit = "__GA_UNIT__";
    private const string UnitDir = "__GA_UNIT_DIR__";

    [ThreadStatic] private static bool inShadow;
    private static readonly object Gate = new object();
    private static readonly Dictionary<string, int> Logged = new Dictionary<string, int>();
    private static Process proc;
    private static long nextId;

    private sealed class Unencodable : Exception
    {
        public Unencodable(string m) : base(m) { }
    }

    private static string Mode()
    {
        var per = Environment.GetEnvironmentVariable("GO_ANYTHING_UNIT_" + new string(Unit.ToUpperInvariant().Select(c => char.IsLetterOrDigit(c) ? c : '_').ToArray()));
        var m = string.IsNullOrEmpty(per) ? Environment.GetEnvironmentVariable("GO_ANYTHING_MODE") : per;
        m = string.IsNullOrEmpty(m) ? "go" : m.ToLowerInvariant();
        if (m != "go" && m != "shadow" && m != "original") { throw new GoAnythingError("unknown mode \"" + m + "\" (use go, shadow or original)"); }
        return m;
    }

    private static void Trace(string fn, string via)
    {
        if (Environment.GetEnvironmentVariable("GO_ANYTHING_TRACE") != null) { Console.Error.WriteLine("go-anything: " + Unit + "." + fn + " -> " + via); }
    }

    /// <summary>Takes says whether the guard at the entry of method fn hands the call to the shim.</summary>
    public static bool Takes(string fn)
    {
        if (inShadow) { return false; }
        var m = Mode();
        Trace(fn, m);
        return m != "original";
    }

    /// <summary>Call runs one exported method through Go (or both, in shadow mode) and returns its result.</summary>
    public static object Call(Type owner, string fn, Type[] types, Type ret, params object[] args)
    {
        if (Mode() == "shadow") { return Shadow(owner, fn, types, ret, args); }
        return ViaGo(fn, ret, args);
    }

    /// <summary>CallGo always runs the Go port; bench uses it to time the bridge.</summary>
    public static object CallGo(string fn, object[] args) => ViaGo(fn, null, args);

    private static object ViaGo(string fn, Type ret, object[] args)
    {
        string[] encoded;
        try { encoded = args.Select(a => Encode(a)).ToArray(); }
        catch (Unencodable e) { throw new GoAnythingError(fn + ": " + e.Message); }
        var resp = Outcome(fn, encoded);
        var stdout = resp.Get("stdout") as string;
        if (!string.IsNullOrEmpty(stdout)) { Console.Write(stdout); }
        var result = (JObj)resp.Get("result");
        if (result.Get("err") is JObj err) { throw MakeError((string)err.Get("type"), (string)err.Get("message")); }
        var v = Decode(result.Get("ok"));
        return ret == null || ret == typeof(void) ? v : ConvertTo(v, ret);
    }

    private static Exception MakeError(string type, string message)
    {
        var t = Type.GetType(type) ?? AppDomain.CurrentDomain.GetAssemblies().Select(a => a.GetType(type)).FirstOrDefault(x => x != null);
        if (t != null && typeof(Exception).IsAssignableFrom(t))
        {
            try { return (Exception)Activator.CreateInstance(t, message); } catch (Exception) { /* some exception types take other arguments */ }
        }
        return new InvalidOperationException(type + ": " + message);
    }

    // ---------- shadow mode ----------
    private static object Shadow(Type owner, string fn, Type[] types, Type ret, object[] args)
    {
        string[] encoded;
        try { encoded = args.Select(a => Encode(a)).ToArray(); } catch (Unencodable) { encoded = null; }
        object result = null;
        Exception thrown = null;
        inShadow = true;
        try { result = owner.GetMethod(fn, BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Static, null, types, null).Invoke(null, args); }
        catch (TargetInvocationException e) { thrown = e.InnerException; }
        finally { inShadow = false; }
        if (encoded != null)
        {
            var origKey = Key(result, thrown?.GetType().FullName);
            try
            {
                var resp = Outcome(fn, encoded);
                var r = (JObj)resp.Get("result");
                var err = r.Get("err") as JObj;
                var goKey = err != null ? Key(null, (string)err.Get("type")) : Key(ConvertQuiet(Decode(r.Get("ok")), ret), null);
                Logged[fn] = (Logged.TryGetValue(fn, out var n) ? n : 0) + 1;
                if (origKey != goKey)
                {
                    Log("{\"v\":1,\"unit\":" + Q(Unit) + ",\"fn\":" + Q(fn) + ",\"match\":false,\"args\":[" + string.Join(",", encoded) + "],\"original\":" + Q(origKey) + ",\"go\":" + Q(goKey) + "}");
                }
                else if (Logged[fn] <= 20) { Log("{\"v\":1,\"unit\":" + Q(Unit) + ",\"fn\":" + Q(fn) + ",\"match\":true}"); }
            }
            catch (Exception e) { Log("{\"v\":1,\"unit\":" + Q(Unit) + ",\"fn\":" + Q(fn) + ",\"match\":false,\"error\":" + Q(e.Message) + "}"); }
        }
        if (thrown != null) { System.Runtime.ExceptionServices.ExceptionDispatchInfo.Capture(thrown).Throw(); }
        return result;
    }

    private static object ConvertQuiet(object v, Type ret)
    {
        try { return ret == null || ret == typeof(void) ? v : ConvertTo(v, ret); } catch (Exception) { return v; }
    }

    private static string Key(object ok, string errType)
    {
        if (errType != null) { return "err:" + errType; }
        try { return "ok:" + Encode(ok); } catch (Unencodable) { return "ok:unencodable"; }
    }

    private static string Q(string s) => JsonSerializer.Serialize(s ?? "");

    private static void Log(string line)
    {
        try
        {
            var dir = Path.Combine(UnitDir, ".go-anything");
            Directory.CreateDirectory(dir);
            File.AppendAllText(Path.Combine(dir, "shadow.jsonl"), line + "\n");
        }
        catch (IOException) { /* shadow logging must never break the caller */ }
    }

    // ---------- the worker ----------
    private static string Worker()
    {
        var env = Environment.GetEnvironmentVariable("GO_ANYTHING_WORKER");
        if (!string.IsNullOrEmpty(env)) { return env; }
        return Path.Combine(Path.GetDirectoryName(UnitDir.TrimEnd('/')), "bin", Unit + "-worker");
    }

    private static void Stop()
    {
        if (proc == null) { return; }
        try { proc.StandardInput.Close(); proc.WaitForExit(2000); } catch (Exception) { try { proc.Kill(); } catch (Exception) { } }
        proc = null;
    }

    private static JObj Outcome(string fn, string[] encoded)
    {
        lock (Gate)
        {
            if (!File.Exists(Worker())) { throw new GoAnythingError("the Go worker " + Worker() + " is missing; run `go-anything build go/" + Unit + "`"); }
            var spawn = Environment.GetEnvironmentVariable("GO_ANYTHING_SYNC") == "spawn";
            if (spawn) { Stop(); }
            if (proc == null)
            {
                var psi = new ProcessStartInfo(Worker()) { RedirectStandardInput = true, RedirectStandardOutput = true, UseShellExecute = false, WorkingDirectory = UnitDir };
                proc = Process.Start(psi);
                AppDomain.CurrentDomain.ProcessExit += (s, e) => Stop();
            }
            nextId++;
            proc.StandardInput.Write("{\"id\":" + nextId + ",\"fn\":" + Q(fn) + ",\"args\":[" + string.Join(",", encoded) + "]}\n");
            proc.StandardInput.Flush();
            var answer = proc.StandardOutput.ReadLine();
            if (spawn) { Stop(); }
            if (string.IsNullOrWhiteSpace(answer)) { throw new GoAnythingError("the Go worker gave no answer"); }
            var resp = (JObj)Parse(answer);
            if (resp.Get("panic") is string panic && panic.Length > 0) { throw new GoAnythingError("the Go port panicked in " + fn + ": " + panic); }
            return resp;
        }
    }

    // ---------- JSON and tagged values ----------
    private sealed class JObj : List<KeyValuePair<string, object>>
    {
        public object Get(string key)
        {
            foreach (var kv in this) { if (kv.Key == key) { return kv.Value; } }
            return null;
        }
    }

    private static object FromElement(JsonElement e)
    {
        switch (e.ValueKind)
        {
            case JsonValueKind.Object:
                var o = new JObj();
                foreach (var p in e.EnumerateObject()) { o.Add(new KeyValuePair<string, object>(p.Name, FromElement(p.Value))); }
                return o;
            case JsonValueKind.Array: return e.EnumerateArray().Select(FromElement).ToList();
            case JsonValueKind.String: return e.GetString();
            case JsonValueKind.True: return true;
            case JsonValueKind.False: return false;
            case JsonValueKind.Number:
                var raw = e.GetRawText();
                if (raw.IndexOfAny(new[] { '.', 'e', 'E' }) >= 0) { return e.GetDouble(); }
                return e.TryGetInt64(out var n) ? (object)n : BigInteger.Parse(raw, CultureInfo.InvariantCulture);
            default: return null;
        }
    }

    private static object Parse(string text)
    {
        using (var doc = JsonDocument.Parse(text)) { return FromElement(doc.RootElement); }
    }

    private static string EncFloat(double d)
    {
        if (double.IsNaN(d)) { return "{\"$t\":\"nan\"}"; }
        if (double.IsInfinity(d)) { return d > 0 ? "{\"$t\":\"inf\"}" : "{\"$t\":\"-inf\"}"; }
        if (d == 0.0 && double.IsNegative(d)) { return "{\"$t\":\"-0\"}"; }
        var r = d.ToString("R", CultureInfo.InvariantCulture);
        if (r.IndexOf('.') < 0 && r.IndexOf('E') < 0) { r += ".0"; }
        return r;
    }

    private static string Encode(object v, int depth = 0)
    {
        if (depth > 64) { throw new Unencodable("nesting is too deep"); }
        switch (v)
        {
            case null: return "null";
            case bool b: return b ? "true" : "false";
            case byte or sbyte or short or ushort or int or uint or long: return Convert.ToString(v, CultureInfo.InvariantCulture);
            case ulong ul: return ul <= long.MaxValue ? ul.ToString(CultureInfo.InvariantCulture) : "{\"$t\":\"int\",\"v\":\"" + ul + "\"}";
            case float f: return EncFloat(double.Parse(f.ToString("R", CultureInfo.InvariantCulture), CultureInfo.InvariantCulture));
            case double d: return EncFloat(d);
            case string s: return Q(s);
            case char c: return Q(c.ToString());
            case byte[] bytes: return "{\"$t\":\"bytes\",\"b64\":\"" + Convert.ToBase64String(bytes) + "\"}";
            case Enum e: return Q(e.ToString());
        }
        if (v is IDictionary dict)
        {
            var parts = new List<string>();
            foreach (DictionaryEntry e in dict)
            {
                if (!(e.Key is string)) { throw new Unencodable("maps with non-string keys cannot be sent to the Go port"); }
                parts.Add(Q((string)e.Key) + ":" + Encode(e.Value, depth + 1));
            }
            return "{" + string.Join(",", parts) + "}";
        }
        if (v is IEnumerable en)
        {
            var items = new List<string>();
            foreach (var x in en) { items.Add(Encode(x, depth + 1)); }
            return "[" + string.Join(",", items) + "]";
        }
        throw new Unencodable(v.GetType().FullName + " values cannot be sent to the Go port");
    }

    private static object Decode(object j)
    {
        if (j is List<object> list) { return list.Select(Decode).ToList(); }
        if (j is JObj o)
        {
            if (o.Count > 0 && o[0].Key == "$t")
            {
                switch ((string)o.Get("$t"))
                {
                    case "nan": return double.NaN;
                    case "inf": return double.PositiveInfinity;
                    case "-inf": return double.NegativeInfinity;
                    case "-0": return -0.0;
                    case "undefined": return null;
                    case "int":
                    case "bigint":
                        var b = BigInteger.Parse((string)o.Get("v"), CultureInfo.InvariantCulture);
                        return b >= long.MinValue && b <= long.MaxValue ? (object)(long)b : b;
                    case "bytes": return Convert.FromBase64String((string)o.Get("b64"));
                    case "tuple":
                    case "set": return ((List<object>)o.Get("items")).Select(Decode).ToList();
                    default: throw new GoAnythingError("the Go port returned a value of kind " + o.Get("$t") + " that C# cannot take");
                }
            }
            var d = new Dictionary<string, object>();
            foreach (var kv in o) { d[kv.Key] = Decode(kv.Value); }
            return d;
        }
        return j;
    }

    private static object ConvertTo(object v, Type t)
    {
        var under = Nullable.GetUnderlyingType(t);
        if (under != null) { return v == null ? null : ConvertTo(v, under); }
        if (v == null)
        {
            if (t.IsValueType) { throw new GoAnythingError("the Go port returned null for a " + t.Name + " method"); }
            return null;
        }
        if (t == typeof(int)) { return checked((int)(long)v); }
        if (t == typeof(long)) { return (long)v; }
        if (t == typeof(short)) { return checked((short)(long)v); }
        if (t == typeof(sbyte)) { return checked((sbyte)(long)v); }
        if (t == typeof(byte)) { return checked((byte)(long)v); }
        if (t == typeof(ushort)) { return checked((ushort)(long)v); }
        if (t == typeof(uint)) { return checked((uint)(long)v); }
        if (t == typeof(ulong)) { return v is long l ? checked((ulong)l) : (ulong)(BigInteger)v; }
        if (t == typeof(double)) { return v is long dl ? (double)dl : (double)v; }
        if (t == typeof(float)) { return v is long fl ? (float)fl : (float)(double)v; }
        if (t == typeof(char)) { return ((string)v)[0]; }
        if (t.IsArray && v is List<object> items)
        {
            var arr = Array.CreateInstance(t.GetElementType(), items.Count);
            for (int i = 0; i < items.Count; i++) { arr.SetValue(ConvertTo(items[i], t.GetElementType()), i); }
            return arr;
        }
        if (t.IsGenericType && v is List<object> seq && t.GetGenericTypeDefinition() != typeof(HashSet<>))
        {
            var list = (IList)Activator.CreateInstance(typeof(List<>).MakeGenericType(t.GetGenericArguments()[0]));
            foreach (var x in seq) { list.Add(ConvertTo(x, t.GetGenericArguments()[0])); }
            return list;
        }
        return v;
    }
}
