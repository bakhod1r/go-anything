// go-anything driver for C# (.NET 8+). A copy lives in go/<unit>/.go-anything/Harness/.
//
// Harness.csproj compiles this file together with the unit (named by GO_ANYTHING_UNIT)
// and any go/*/bindings/**/*.cs shim. The exports are the public static methods of
// the class named like the file. Subcommands: exports, record, serve, bench, scan.
// Only the base class library is used. It has been written without a .NET SDK at
// hand and has not been run.
using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Numerics;
using System.Reflection;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;

internal sealed class GaUnencodable : Exception
{
    public GaUnencodable(string m) : base(m) { }
}

internal sealed class GaDrop : Exception
{
    public GaDrop(string m) : base(m) { }
}

/// <summary>A JSON object that keeps the order of its keys.</summary>
internal sealed class JObj : List<KeyValuePair<string, object>>
{
    public object Get(string key)
    {
        foreach (var kv in this)
        {
            if (kv.Key == key) { return kv.Value; }
        }
        return null;
    }
}

internal static class Program
{
    private const string BeginMark = ">>> go-anything:";
    private const string EndMark = "<<< go-anything:";
    private static TextWriter real;
    private static Type unitType;
    private static string unitPath = "";
    private static string repoPath = "";
    private static readonly Dictionary<string, MethodInfo> Methods = new Dictionary<string, MethodInfo>();

    // ---------- JSON ----------
    private static object FromElement(JsonElement e)
    {
        switch (e.ValueKind)
        {
            case JsonValueKind.Object:
                var o = new JObj();
                foreach (var p in e.EnumerateObject()) { o.Add(new KeyValuePair<string, object>(p.Name, FromElement(p.Value))); }
                return o;
            case JsonValueKind.Array:
                var l = new List<object>();
                foreach (var x in e.EnumerateArray()) { l.Add(FromElement(x)); }
                return l;
            case JsonValueKind.String: return e.GetString();
            case JsonValueKind.True: return true;
            case JsonValueKind.False: return false;
            case JsonValueKind.Number:
                var raw = e.GetRawText();
                if (raw.IndexOfAny(new[] { '.', 'e', 'E' }) >= 0) { return e.GetDouble(); }
                if (e.TryGetInt64(out var n)) { return n; }
                return BigInteger.Parse(raw, CultureInfo.InvariantCulture);
            default: return null;
        }
    }

    private static object ParseJson(string text)
    {
        using (var doc = JsonDocument.Parse(text)) { return FromElement(doc.RootElement); }
    }

    // ---------- tagged value codec ----------
    private static string EncStr(string s)
    {
        for (int i = 0; i < s.Length; i++)
        {
            if (char.IsHighSurrogate(s[i]))
            {
                if (i + 1 >= s.Length || !char.IsLowSurrogate(s[i + 1])) { throw new GaUnencodable("string is not valid UTF-8"); }
                i++;
            }
            else if (char.IsLowSurrogate(s[i])) { throw new GaUnencodable("string is not valid UTF-8"); }
        }
        return JsonSerializer.Serialize(s, new JsonSerializerOptions { Encoder = System.Text.Encodings.Web.JavaScriptEncoder.UnsafeRelaxedJsonEscaping });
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
        if (depth > 64) { throw new GaUnencodable("nesting is too deep"); }
        switch (v)
        {
            case null: return "null";
            case bool b: return b ? "true" : "false";
            case byte or sbyte or short or ushort or int or uint or long: return Convert.ToString(v, CultureInfo.InvariantCulture);
            case ulong ul: return ul <= long.MaxValue ? ul.ToString(CultureInfo.InvariantCulture) : "{\"$t\":\"int\",\"v\":\"" + ul + "\"}";
            case BigInteger bi: return bi >= long.MinValue && bi <= long.MaxValue ? bi.ToString() : "{\"$t\":\"int\",\"v\":\"" + bi + "\"}";
            case float f: return EncFloat(double.Parse(f.ToString("R", CultureInfo.InvariantCulture), CultureInfo.InvariantCulture));
            case double d: return EncFloat(d);
            case decimal: throw new GaUnencodable("decimal values are not supported");
            case string s: return EncStr(s);
            case char c: return EncStr(c.ToString());
            case byte[] bytes: return "{\"$t\":\"bytes\",\"b64\":\"" + Convert.ToBase64String(bytes) + "\"}";
            case DateTime dt: return "{\"$t\":\"date\",\"v\":\"" + dt.ToUniversalTime().ToString("yyyy-MM-dd'T'HH:mm:ss.fffffff'Z'", CultureInfo.InvariantCulture) + "\"}";
            case Enum e: return EncStr(e.ToString());
            case JObj jo:
                var fields = jo.Select(kv => EncStr(kv.Key) + ":" + Encode(kv.Value, depth + 1));
                return "{" + string.Join(",", fields) + "}";
        }
        if (v is IDictionary dict)
        {
            bool strKeys = true;
            foreach (var k in dict.Keys) { strKeys &= k is string; }
            var parts = new List<string>();
            if (strKeys)
            {
                bool tagged = dict.Contains("$t");
                foreach (DictionaryEntry e in dict)
                {
                    var k = EncStr((string)e.Key);
                    var x = Encode(e.Value, depth + 1);
                    parts.Add(tagged ? "[" + k + "," + x + "]" : k + ":" + x);
                }
                return tagged ? "{\"$t\":\"object\",\"entries\":[" + string.Join(",", parts) + "]}" : "{" + string.Join(",", parts) + "}";
            }
            foreach (DictionaryEntry e in dict) { parts.Add("[" + Encode(e.Key, depth + 1) + "," + Encode(e.Value, depth + 1) + "]"); }
            return "{\"$t\":\"map\",\"entries\":[" + string.Join(",", parts) + "]}";
        }
        if (v is IEnumerable en)
        {
            var parts = new List<string>();
            foreach (var x in en) { parts.Add(Encode(x, depth + 1)); }
            if (v.GetType().Name.StartsWith("HashSet", StringComparison.Ordinal) || v.GetType().Name.StartsWith("SortedSet", StringComparison.Ordinal))
            {
                parts.Sort(StringComparer.Ordinal);
                return "{\"$t\":\"set\",\"items\":[" + string.Join(",", parts) + "],\"ordered\":false}";
            }
            return "[" + string.Join(",", parts) + "]";
        }
        throw new GaUnencodable(v.GetType().FullName + " values cannot be recorded");
    }

    private static object Decode(object j)
    {
        if (j is List<object> list) { return list.Select(Decode).ToList(); }
        if (j is JObj o)
        {
            if (o.Count > 0 && o[0].Key == "$t") { return DecodeTagged(o); }
            var outObj = new JObj();
            foreach (var kv in o) { outObj.Add(new KeyValuePair<string, object>(kv.Key, Decode(kv.Value))); }
            return outObj;
        }
        return j;
    }

    private static object DecodeTagged(JObj j)
    {
        switch ((string)j.Get("$t"))
        {
            case "nan": return double.NaN;
            case "inf": return double.PositiveInfinity;
            case "-inf": return double.NegativeInfinity;
            case "-0": return -0.0;
            case "undefined": return null;
            case "int":
            case "bigint":
                var b = BigInteger.Parse((string)j.Get("v"), CultureInfo.InvariantCulture);
                return b >= long.MinValue && b <= long.MaxValue ? (object)(long)b : b;
            case "bytes": return Convert.FromBase64String((string)j.Get("b64"));
            case "date": return DateTime.Parse((string)j.Get("v"), CultureInfo.InvariantCulture, DateTimeStyles.AdjustToUniversal | DateTimeStyles.AssumeUniversal);
            case "tuple":
            case "set": return ((List<object>)j.Get("items")).Select(Decode).ToList();
            case "map":
                var m = new JObj();
                foreach (var e in (List<object>)j.Get("entries")) { var kv = (List<object>)e; m.Add(new KeyValuePair<string, object>(Convert.ToString(Decode(kv[0]), CultureInfo.InvariantCulture), Decode(kv[1]))); }
                return m;
            case "object":
                var o = new JObj();
                foreach (var e in (List<object>)j.Get("entries")) { var kv = (List<object>)e; o.Add(new KeyValuePair<string, object>((string)kv[0], Decode(kv[1]))); }
                return o;
            case "instance": return Decode(j.Get("fields"));
            default: throw new ArgumentException("unknown tag " + j.Get("$t"));
        }
    }

    // ---------- converting decoded values to parameter types ----------
    private static long ToLong(object v, long min, long max, string what)
    {
        if (v is long x)
        {
            if (x < min || x > max) { throw new GaDrop("argument " + x + " is out of range for " + what); }
            return x;
        }
        throw new GaDrop("expected an integer for " + what);
    }

    private static object Convert2(object v, Type t)
    {
        var under = Nullable.GetUnderlyingType(t);
        if (under != null)
        {
            return v == null ? null : Convert2(v, under);
        }
        if (v == null)
        {
            if (t.IsValueType) { throw new GaDrop("null for a " + t.Name + " parameter"); }
            return null;
        }
        if (t == typeof(int)) { return (int)ToLong(v, int.MinValue, int.MaxValue, "int"); }
        if (t == typeof(long)) { return ToLong(v, long.MinValue, long.MaxValue, "long"); }
        if (t == typeof(short)) { return (short)ToLong(v, short.MinValue, short.MaxValue, "short"); }
        if (t == typeof(sbyte)) { return (sbyte)ToLong(v, sbyte.MinValue, sbyte.MaxValue, "sbyte"); }
        if (t == typeof(byte)) { return (byte)ToLong(v, byte.MinValue, byte.MaxValue, "byte"); }
        if (t == typeof(ushort)) { return (ushort)ToLong(v, ushort.MinValue, ushort.MaxValue, "ushort"); }
        if (t == typeof(uint)) { return (uint)ToLong(v, uint.MinValue, uint.MaxValue, "uint"); }
        if (t == typeof(ulong))
        {
            if (v is long l && l >= 0) { return (ulong)l; }
            if (v is BigInteger bi && bi >= 0 && bi <= ulong.MaxValue) { return (ulong)bi; }
            throw new GaDrop("argument is out of range for ulong");
        }
        if (t == typeof(double) || t == typeof(float))
        {
            double d = v is double dd ? dd : v is long ll ? ll : throw new GaDrop("expected a number");
            return t == typeof(double) ? (object)d : (float)d;
        }
        if (t == typeof(bool)) { return v is bool ? v : throw new GaDrop("expected a boolean"); }
        if (t == typeof(string)) { return v is string ? v : throw new GaDrop("expected a string"); }
        if (t == typeof(char)) { return v is string cs && cs.Length == 1 ? cs[0] : throw new GaDrop("expected a one-character string"); }
        if (t == typeof(byte[])) { return v is byte[] ? v : throw new GaDrop("expected bytes"); }
        if (t == typeof(object)) { return v; }
        if (t.IsArray)
        {
            if (!(v is List<object> items)) { throw new GaDrop("expected a list for " + t.Name); }
            var arr = Array.CreateInstance(t.GetElementType(), items.Count);
            for (int i = 0; i < items.Count; i++) { arr.SetValue(Convert2(items[i], t.GetElementType()), i); }
            return arr;
        }
        if (t.IsGenericType)
        {
            var def = t.GetGenericTypeDefinition();
            var args = t.GetGenericArguments();
            if (def == typeof(List<>) || def == typeof(IList<>) || def == typeof(IEnumerable<>) || def == typeof(ICollection<>) || def == typeof(IReadOnlyList<>) || def == typeof(IReadOnlyCollection<>))
            {
                if (!(v is List<object> items)) { throw new GaDrop("expected a list"); }
                var list = (IList)Activator.CreateInstance(typeof(List<>).MakeGenericType(args[0]));
                foreach (var x in items) { list.Add(Convert2(x, args[0])); }
                return list;
            }
            if (def == typeof(HashSet<>) || def == typeof(ISet<>))
            {
                if (!(v is List<object> items)) { throw new GaDrop("expected a list"); }
                var set = Activator.CreateInstance(typeof(HashSet<>).MakeGenericType(args[0]));
                var add = set.GetType().GetMethod("Add");
                foreach (var x in items) { add.Invoke(set, new[] { Convert2(x, args[0]) }); }
                return set;
            }
            if ((def == typeof(Dictionary<,>) || def == typeof(IDictionary<,>)) && args[0] == typeof(string))
            {
                if (!(v is JObj obj)) { throw new GaDrop("expected an object"); }
                var dict = (IDictionary)Activator.CreateInstance(typeof(Dictionary<,>).MakeGenericType(args));
                foreach (var kv in obj) { dict[kv.Key] = Convert2(kv.Value, args[1]); }
                return dict;
            }
        }
        throw new GaDrop("parameter type " + t.FullName + " is not supported");
    }

    // ---------- source helpers ----------
    private static string StripBlock(string source)
    {
        if (!source.Contains(BeginMark)) { return source; }
        var sb = new StringBuilder();
        bool inside = false;
        foreach (var line in Regex.Split(source, "(?<=\n)"))
        {
            if (!inside && line.Contains(BeginMark)) { inside = true; }
            else if (inside && line.Contains(EndMark)) { inside = false; }
            else if (!inside) { sb.Append(line); }
        }
        return sb.ToString();
    }

    private static int LineOf(string src, int offset)
    {
        int n = 1;
        for (int i = 0; i < offset && i < src.Length; i++) { if (src[i] == '\n') { n++; } }
        return n;
    }

    private static int Matching(string s, int open, char o, char c)
    {
        int depth = 0;
        for (int i = open; i < s.Length; i++)
        {
            char ch = s[i];
            if (ch == '/' && i + 1 < s.Length && s[i + 1] == '/') { i = s.IndexOf('\n', i); if (i < 0) { return s.Length; } }
            else if (ch == '/' && i + 1 < s.Length && s[i + 1] == '*') { i = s.IndexOf("*/", i + 2, StringComparison.Ordinal); if (i < 0) { return s.Length; } i++; }
            else if (ch == '"' || ch == '\'') { for (i++; i < s.Length && s[i] != ch; i++) { if (s[i] == '\\') { i++; } } }
            else if (ch == o) { depth++; }
            else if (ch == c) { depth--; if (depth == 0) { return i + 1; } }
        }
        return s.Length;
    }

    // ---------- hints ----------
    private static string CsName(Type t)
    {
        if (t == typeof(int)) return "int";
        if (t == typeof(long)) return "long";
        if (t == typeof(short)) return "short";
        if (t == typeof(sbyte)) return "sbyte";
        if (t == typeof(byte)) return "byte";
        if (t == typeof(ushort)) return "ushort";
        if (t == typeof(uint)) return "uint";
        if (t == typeof(ulong)) return "ulong";
        if (t == typeof(float)) return "float";
        if (t == typeof(double)) return "double";
        if (t == typeof(bool)) return "bool";
        if (t == typeof(string)) return "string";
        if (t == typeof(char)) return "char";
        if (t.IsArray) return CsName(t.GetElementType()) + "[]";
        if (t.IsGenericType)
        {
            var name = t.Name.Substring(0, t.Name.IndexOf('`'));
            return name + "<" + string.Join(",", t.GetGenericArguments().Select(CsName)) + ">";
        }
        return t.Name;
    }

    private static bool IsIntegral(Type t) =>
        t == typeof(int) || t == typeof(long) || t == typeof(short) || t == typeof(sbyte) || t == typeof(byte) || t == typeof(ushort) || t == typeof(uint) || t == typeof(ulong);

    private static string HintOf(Type t)
    {
        var under = Nullable.GetUnderlyingType(t);
        if (under != null) { var h = HintOf(under); return h.EndsWith("?") || h == "any" ? h : h + "?"; }
        if (IsIntegral(t)) return "int";
        if (t == typeof(double) || t == typeof(float)) return "float";
        if (t == typeof(bool)) return "bool";
        if (t == typeof(string) || t == typeof(char)) return "string";
        if (t == typeof(byte[])) return "bytes";
        if (t.IsArray) return "list<" + HintOf(t.GetElementType()).TrimEnd('?') + ">";
        if (t.IsGenericType)
        {
            var def = t.GetGenericTypeDefinition();
            var args = t.GetGenericArguments();
            if (def == typeof(HashSet<>) || def == typeof(ISet<>)) return "set";
            if (def == typeof(Dictionary<,>) || def == typeof(IDictionary<,>)) return "dict";
            if (def == typeof(List<>) || def == typeof(IList<>) || def == typeof(IEnumerable<>) || def == typeof(ICollection<>) || def == typeof(IReadOnlyList<>) || def == typeof(IReadOnlyCollection<>))
            {
                return "list<" + HintOf(args[0]).TrimEnd('?') + ">";
            }
        }
        return "any";
    }

    private static bool Supported(Type t)
    {
        var under = Nullable.GetUnderlyingType(t);
        if (under != null) { return Supported(under); }
        if (IsIntegral(t) || t == typeof(double) || t == typeof(float) || t == typeof(bool) || t == typeof(string) || t == typeof(char) || t == typeof(object)) { return true; }
        if (t.IsArray) { return Supported(t.GetElementType()); }
        if (t.IsGenericType)
        {
            var def = t.GetGenericTypeDefinition();
            if (def == typeof(List<>) || def == typeof(IList<>) || def == typeof(IEnumerable<>) || def == typeof(ICollection<>) || def == typeof(IReadOnlyList<>) || def == typeof(IReadOnlyCollection<>) || def == typeof(HashSet<>) || def == typeof(ISet<>))
            {
                return Supported(t.GetGenericArguments()[0]);
            }
            if (def == typeof(Dictionary<,>) || def == typeof(IDictionary<,>)) { return t.GetGenericArguments()[0] == typeof(string) && Supported(t.GetGenericArguments()[1]); }
        }
        return false;
    }

    private static string Qualify(string name)
    {
        if (name.IndexOf('.') >= 0) { return name; }
        foreach (var ns in new[] { "System.", "System.IO.", "System.Collections.Generic.", "System.Globalization.", "System.Text.", "System.Threading.", "System.Linq." })
        {
            foreach (var asm in AppDomain.CurrentDomain.GetAssemblies())
            {
                var t = asm.GetType(ns + name);
                if (t != null) { return t.FullName; }
            }
        }
        foreach (var t in typeof(Program).Assembly.GetTypes()) { if (t.Name == name) { return t.FullName; } }
        return name;
    }

    // ---------- discovery ----------
    private static string Describe(string unit, string repo)
    {
        var src = StripBlock(File.ReadAllText(unit));
        var rel = Path.GetRelativePath(repo, unit).Replace('\\', '/');
        var baseName = Path.GetFileNameWithoutExtension(unit);
        unitType = typeof(Program).Assembly.GetTypes().FirstOrDefault(t => t.Name == baseName && t.IsClass && t.IsPublic)
            ?? throw new InvalidOperationException("no public class named " + baseName + " in " + unit);
        var ms = unitType.GetMethods(BindingFlags.Public | BindingFlags.Static | BindingFlags.DeclaredOnly)
            .Where(m => !m.IsSpecialName && !m.Name.StartsWith("_", StringComparison.Ordinal)).ToList();
        var counts = ms.GroupBy(m => m.Name).ToDictionary(g => g.Key, g => g.Count());
        var exports = new List<string>();
        var kept = new List<KeyValuePair<string, string>>();
        Methods.Clear();
        var positions = ms.ToDictionary(m => m, m => { var x = Regex.Match(src, @"\bstatic\b[^;{=]*?\b" + Regex.Escape(m.Name) + @"\s*\("); return x.Success ? x.Index : int.MaxValue; });
        foreach (var m in ms.OrderBy(m => positions[m]).ThenBy(m => m.Name, StringComparer.Ordinal))
        {
            string reason = null;
            if (counts[m.Name] > 1) { reason = "overloaded: only one method of a name is supported"; }
            else if (m.IsGenericMethodDefinition) { reason = "is generic"; }
            foreach (var p in m.GetParameters())
            {
                if (reason != null) { break; }
                if (p.ParameterType.IsByRef || p.IsOut) { reason = "takes ref or out parameters (" + p.Name + ")"; }
                else if (p.GetCustomAttribute<ParamArrayAttribute>() != null) { reason = "takes params arguments"; }
                else if (typeof(Delegate).IsAssignableFrom(p.ParameterType)) { reason = "takes a callback (" + p.Name + ")"; }
                else if (p.ParameterType == typeof(decimal)) { reason = "uses decimal (kept: decimal values are not supported)"; }
                else if (!Supported(p.ParameterType)) { reason = "parameter " + p.Name + " has the unsupported type " + p.ParameterType.FullName; }
            }
            var rt = m.ReturnType;
            var asyncResult = typeof(System.Threading.Tasks.Task).IsAssignableFrom(rt);
            if (reason == null && asyncResult && rt.IsGenericType) { rt = rt.GetGenericArguments()[0]; }
            else if (reason == null && asyncResult) { rt = typeof(void); }
            if (reason == null && rt != typeof(void) && !Supported(rt)) { reason = "returns the unsupported type " + rt.FullName; }
            var pos = positions[m];
            var body = "";
            var line = 0;
            if (pos != int.MaxValue)
            {
                var open = src.IndexOf('(', pos);
                var after = Matching(src, open, '(', ')');
                var brace = src.IndexOf('{', after);
                var arrow = src.IndexOf("=>", after, StringComparison.Ordinal);
                var semi = src.IndexOf(';', after);
                if (brace >= 0 && (semi < 0 || brace < semi) && (arrow < 0 || brace < arrow)) { body = src.Substring(brace, Matching(src, brace, '{', '}') - brace); }
                else if (arrow >= 0) { body = src.Substring(arrow, Math.Max(0, (semi < 0 ? src.Length : semi) - arrow)); }
                line = LineOf(src, pos);
            }
            if (reason == null && Regex.IsMatch(body, @"\bEnvironment\s*\.\s*GetEnvironmentVariable")) { reason = "reads the environment (GetEnvironmentVariable)"; }
            if (reason == null && Regex.IsMatch(body, @"\byield\s+return\b")) { reason = "returns an iterator"; }
            if (reason != null) { kept.Add(new KeyValuePair<string, string>(m.Name, reason)); continue; }
            Methods[m.Name] = m;
            var ps = m.GetParameters();
            var sb = new StringBuilder("{");
            sb.Append("\"name\":" + EncStr(m.Name) + ",\"owner\":\"\",\"file\":" + EncStr(rel) + ",\"line\":" + line + ",\"params\":[");
            var mutates = new List<string>();
            for (int i = 0; i < ps.Length; i++)
            {
                var p = ps[i];
                string dflt = "null";
                if (p.HasDefaultValue && p.RawDefaultValue != null && !(p.RawDefaultValue is DBNull)) { try { dflt = Encode(p.RawDefaultValue); } catch (GaUnencodable) { dflt = "null"; } }
                if (i > 0) { sb.Append(','); }
                sb.Append("{\"name\":" + EncStr(p.Name) + ",\"hint\":" + EncStr(HintOf(p.ParameterType)) + ",\"native\":" + EncStr(CsName(Nullable.GetUnderlyingType(p.ParameterType) ?? p.ParameterType))
                    + ",\"optional\":" + (p.HasDefaultValue ? "true" : "false") + ",\"default\":" + dflt + ",\"out\":false}");
                if ((p.ParameterType.IsArray || (p.ParameterType.IsGenericType && !body.Equals(""))) && body != "")
                {
                    var q = Regex.Escape(p.Name);
                    if (Regex.IsMatch(body, @"\b" + q + @"\s*\[[^\]]*\]\s*(?:[-+*/%&|^]|<<|>>)?=(?!=)") || Regex.IsMatch(body, @"\b" + q + @"\s*\.\s*(Add|AddRange|Remove|RemoveAt|Clear|Sort|Reverse|Insert|Push|Pop)\s*\(") || Regex.IsMatch(body, @"Array\s*\.\s*(Sort|Reverse|Fill|Clear)\s*\(\s*" + q + @"\b"))
                    {
                        mutates.Add(p.Name);
                    }
                }
            }
            sb.Append("],\"returns_hint\":" + EncStr(rt == typeof(void) ? "any" : HintOf(rt)) + ",\"throws\":[");
            var throws = new List<string>();
            foreach (Match tm in Regex.Matches(body, @"\bthrow\s+new\s+([\w.]+)\s*[(<]"))
            {
                throws.Add("{\"type\":" + EncStr(Qualify(tm.Groups[1].Value)) + ",\"line\":" + (line + body.Substring(0, tm.Index).Count(ch => ch == '\n')) + "}");
            }
            mutates.Sort(StringComparer.Ordinal);
            sb.Append(string.Join(",", throws) + "],\"mutates\":[" + string.Join(",", mutates.Select(EncStr)) + "],\"prints\":" + (Regex.IsMatch(body, @"\bConsole\s*\.\s*(Write|WriteLine)\b") ? "true" : "false") + ",\"async\":false}");
            exports.Add(sb.ToString());
        }
        var keptJson = kept.OrderBy(k => k.Key, StringComparer.Ordinal).Select(k => "{\"name\":" + EncStr(k.Key) + ",\"reason\":" + EncStr(k.Value) + "}");
        return "{\"module_kind\":\"cs\",\"exports\":[" + string.Join(",", exports) + "],\"kept\":[" + string.Join(",", keptJson) + "]}";
    }

    // ---------- scan ----------
    private static string ScanOne(string repo, string rel)
    {
        var src = StripBlock(File.ReadAllText(Path.Combine(repo, rel)));
        var external = new SortedSet<string>(StringComparer.Ordinal);
        foreach (Match um in Regex.Matches(src, @"(?m)^\s*(?:global\s+)?using\s+(?:static\s+)?([\w.]+)\s*;"))
        {
            var ns = um.Groups[1].Value;
            if (!ns.StartsWith("System", StringComparison.Ordinal) && !ns.StartsWith("Microsoft", StringComparison.Ordinal)) { external.Add(ns.Split('.')[0]); }
        }
        var risks = new SortedSet<string>(StringComparer.Ordinal);
        var table = new (string, string)[] {
            ("filesystem", @"System\.IO\.File|\bFile\.|\bDirectory\.|FileStream|StreamReader|StreamWriter"),
            ("network", @"HttpClient|WebClient|System\.Net|Socket"),
            ("subprocess", @"Process\.Start|ProcessStartInfo"),
            ("randomness", @"\bRandom\b|Guid\.NewGuid|RandomNumberGenerator"),
            ("clock", @"DateTime\.(Now|UtcNow|Today)|DateTimeOffset\.(Now|UtcNow)|Stopwatch|Environment\.TickCount"),
        };
        foreach (var (name, re) in table) { if (Regex.IsMatch(src, re)) { risks.Add(name); } }
        var envReads = Regex.Matches(src, @"Environment\s*\.\s*GetEnvironmentVariable").Count;
        if (envReads > 0) { risks.Add("environment"); }
        var regex = Regex.IsMatch(src, @"System\.Text\.RegularExpressions|\bRegex\b");
        return "{\"unit\":" + EncStr(rel) + ",\"size\":" + src.Length + ",\"lines\":" + (src.Split('\n').Length)
            + ",\"imports\":{\"local\":[],\"external\":[" + string.Join(",", external.Select(EncStr)) + "]},\"regex\":" + (regex ? "true" : "false")
            + ",\"env_reads\":" + envReads + ",\"risks\":[" + string.Join(",", risks.Select(EncStr)) + "]}";
    }

    // ---------- execution ----------
    private static string[] Execute(string name, List<object> raw)
    {
        if (!Methods.TryGetValue(name, out var m)) { throw new GaDrop(name + " is not an exported function"); }
        var ps = m.GetParameters();
        var args = new object[ps.Length];
        for (int i = 0; i < ps.Length; i++)
        {
            if (i < raw.Count) { args[i] = Convert2(Decode(raw[i]), ps[i].ParameterType); }
            else if (ps[i].HasDefaultValue) { args[i] = ps[i].DefaultValue; }
            else { throw new GaDrop("missing argument " + i); }
        }
        if (raw.Count > ps.Length) { throw new GaDrop("too many arguments"); }
        var oldOut = Console.Out;
        var buf = new StringWriter();
        Console.SetOut(buf);
        object result = null;
        Exception thrown = null;
        try
        {
            result = m.Invoke(null, args);
            if (result is System.Threading.Tasks.Task task)
            {
                task.GetAwaiter().GetResult();
                var rp = task.GetType().GetProperty("Result");
                result = rp != null && rp.PropertyType.Name != "VoidTaskResult" ? rp.GetValue(task) : null;
            }
        }
        catch (TargetInvocationException e) { thrown = e.InnerException ?? e; }
        finally
        {
            Console.Out.Flush();
            Console.SetOut(oldOut);
        }
        string after;
        try { after = string.Join(",", args.Select(a => Encode(a))); }
        catch (GaUnencodable e) { throw new GaDrop("arguments after the call: " + e.Message); }
        string res;
        try
        {
            res = thrown != null
                ? "{\"err\":{\"type\":" + EncStr(thrown.GetType().FullName) + ",\"message\":" + EncStr(thrown.Message ?? "") + "}}"
                : "{\"ok\":" + Encode(m.ReturnType == typeof(void) || m.ReturnType == typeof(System.Threading.Tasks.Task) ? null : result) + "}";
        }
        catch (GaUnencodable e) { throw new GaDrop("result: " + e.Message); }
        return new[] { res, after, buf.ToString() };
    }

    private static void Write(string s)
    {
        real.Write(s + "\n");
        real.Flush();
    }

    private static void CmdRecord(string inFile, string outFile)
    {
        var lines = new List<string>();
        foreach (var line in File.ReadAllLines(inFile))
        {
            if (line.Trim().Length == 0) { continue; }
            var req = (JObj)ParseJson(line);
            try
            {
                var r = Execute((string)req.Get("fn"), (List<object>)req.Get("args"));
                lines.Add("{\"result\":" + r[0] + ",\"args_after\":[" + r[1] + "],\"stdout\":" + EncStr(r[2]) + "}");
            }
            catch (Exception e) when (e is GaDrop || e is GaUnencodable) { lines.Add("{\"drop\":" + EncStr(e.Message) + "}"); }
        }
        File.WriteAllText(outFile, string.Concat(lines.Select(l => l + "\n")), new UTF8Encoding(false));
    }

    private static void CmdServe()
    {
        string line;
        while ((line = Console.In.ReadLine()) != null)
        {
            if (line.Trim().Length == 0) { continue; }
            JObj req;
            try { req = (JObj)ParseJson(line); }
            catch (Exception e) { Write("{\"id\":null,\"result\":{\"err\":{\"type\":\"BadRequest\",\"message\":" + EncStr(e.Message) + "}},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}"); continue; }
            var idv = req.Get("id");
            var id = idv == null ? "null" : Convert.ToString(idv, CultureInfo.InvariantCulture);
            if ((string)req.Get("fn") == "__exports")
            {
                var names = Methods.Keys.OrderBy(k => k, StringComparer.Ordinal).ToList();
                Write("{\"id\":" + id + ",\"result\":{\"ok\":" + Encode(names) + "},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
                continue;
            }
            try
            {
                var r = Execute((string)req.Get("fn"), (req.Get("args") as List<object>) ?? new List<object>());
                Write("{\"id\":" + id + ",\"result\":" + r[0] + ",\"panic\":\"\",\"args_after\":[" + r[1] + "],\"stdout\":" + EncStr(r[2]) + "}");
            }
            catch (Exception e) when (e is GaDrop || e is GaUnencodable)
            {
                Write("{\"id\":" + id + ",\"result\":{\"err\":{\"type\":\"Unencodable\",\"message\":" + EncStr(e.Message) + "}},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
            }
        }
    }

    private static long Timed(List<(string, List<object>)> calls, Func<string, object[], object> run)
    {
        var sets = new List<object[]>();
        foreach (var (fn, raw) in calls)
        {
            var ps = Methods[fn].GetParameters();
            try { sets.Add(Enumerable.Range(0, ps.Length).Select(i => Convert2(Decode(raw[i]), ps[i].ParameterType)).ToArray()); }
            catch (GaDrop) { sets.Add(null); }
        }
        var old = Console.Out;
        Console.SetOut(new StringWriter());
        var sw = System.Diagnostics.Stopwatch.StartNew();
        for (int i = 0; i < calls.Count; i++)
        {
            if (sets[i] == null) { continue; }
            try { run(calls[i].Item1, sets[i]); } catch (Exception) { /* an error is an outcome too */ }
        }
        sw.Stop();
        Console.SetOut(old);
        return sw.ElapsedTicks * (1_000_000_000L / System.Diagnostics.Stopwatch.Frequency);
    }

    private static void CmdBench(string casesFile, int passes)
    {
        var shim = typeof(Program).Assembly.GetType("GoAnything") ?? throw new InvalidOperationException("the shim is not compiled in: add go/<unit>/bindings/GoAnything.cs to the harness");
        var callGo = shim.GetMethod("CallGo", BindingFlags.Public | BindingFlags.Static);
        var calls = new List<(string, List<object>)>();
        foreach (var line in File.ReadAllLines(casesFile))
        {
            if (line.Trim().Length == 0) { continue; }
            var c = (JObj)ParseJson(line);
            if (Methods.ContainsKey((string)c.Get("fn"))) { calls.Add(((string)c.Get("fn"), (List<object>)c.Get("args"))); }
        }
        Func<string, object[], object> original = (fn, a) => Methods[fn].Invoke(null, a);
        Func<string, object[], object> viaShim = (fn, a) => callGo.Invoke(null, new object[] { fn, a });
        Timed(calls, original);
        Timed(calls, viaShim);
        long ta = 0, tb = 0;
        for (int p = 0; p < passes; p++) { ta += Timed(calls, original); tb += Timed(calls, viaShim); }
        Write("{\"calls\":" + calls.Count + ",\"passes\":" + passes + ",\"original_ns\":" + ta + ",\"shim_ns\":" + tb + "}");
    }

    public static int Main(string[] argv)
    {
        real = new StreamWriter(Console.OpenStandardOutput(), new UTF8Encoding(false)) { AutoFlush = true, NewLine = "\n" };
        Console.SetOut(Console.Error);
        if (argv.Length == 0) { Console.Error.WriteLine("usage: exports|record|serve|bench|scan ..."); return 2; }
        var repoEnv = Environment.GetEnvironmentVariable("GO_ANYTHING_REPO");
        repoPath = Path.GetFullPath(string.IsNullOrEmpty(repoEnv) ? Directory.GetCurrentDirectory() : repoEnv);
        switch (argv[0])
        {
            case "exports":
                unitPath = Path.GetFullPath(argv[1]);
                Write(Describe(unitPath, repoPath));
                return 0;
            case "record":
                unitPath = Path.GetFullPath(argv[1]);
                Describe(unitPath, repoPath);
                CmdRecord(argv[2], argv[3]);
                return 0;
            case "serve":
                unitPath = Path.GetFullPath(argv[1]);
                Describe(unitPath, repoPath);
                CmdServe();
                return 0;
            case "bench":
                unitPath = Path.GetFullPath(argv[1]);
                Describe(unitPath, repoPath);
                CmdBench(argv[2], Math.Max(1, argv.Length > 4 ? int.Parse(argv[4], CultureInfo.InvariantCulture) : 3));
                return 0;
            case "scan":
                var repo = Path.GetFullPath(argv[1]);
                var result = new List<string>();
                string rel;
                while ((rel = Console.In.ReadLine()) != null)
                {
                    rel = rel.Trim();
                    if (rel.Length == 0) { continue; }
                    try
                    {
                        var scan = ScanOne(repo, rel);
                        var err = "";
                        var described = "\"module_kind\":\"\",\"exports\":[],\"kept\":[]";
                        try
                        {
                            var d = Describe(Path.Combine(repo, rel), repo);
                            described = d.Substring(1, d.Length - 2);
                        }
                        catch (Exception e) { err = (e.Message ?? "").Split('\n')[0]; }
                        result.Add(scan.Substring(0, scan.Length - 1) + ",\"error\":" + EncStr(err) + "," + described + "}");
                    }
                    catch (Exception e)
                    {
                        result.Add("{\"unit\":" + EncStr(rel) + ",\"error\":" + EncStr((e.Message ?? "").Split('\n')[0]) + ",\"exports\":[],\"kept\":[],\"module_kind\":\"\",\"imports\":{\"local\":[],\"external\":[]},\"risks\":[]}");
                    }
                }
                Write("[" + string.Join(",", result) + "]");
                return 0;
        }
        Console.Error.WriteLine("unknown subcommand " + argv[0]);
        return 2;
    }
}
