# C# units

Status: tested only, unverified: no .NET SDK was available, so the harness, the shim, the guards'
generated C# and the fixture have never been compiled or run. The Go side (guard insertion and its
removal, scanning, configuration) is unit tested.

How the original runs: a generated harness project (`Harness.csproj` and `Program.cs`, embedded in
the binary, written under `go/<unit>/.go-anything/Harness/`) compiles the unit and the shims in
`go/*/bindings` and runs through `dotnet run` (.NET 8 SDK). The exports are the `public static`
methods of the public class named like the file, found by reflection; parameter names, defaults and
types come from reflection. Overloads, generics, `ref`, `out`, `params`, delegates, `decimal`
(`decimal` is kept: its exactness has no Go equivalent) and iterators are kept with a reason. The
harness runs with `InvariantGlobalization`, so culture-sensitive calls (`ToUpper`, `ToString` of a
number) record with the invariant culture. The unit is one file: other project files are not
compiled in.

How the port is called after `enable`: `enable` inserts a guard at the entry of each exported
method and writes `go/<unit>/bindings/GoAnything.cs`; make sure your project compiles it. A body that
is an expression (`=> ..`), an async method, or a `ref` parameter is refused.

## Construct mapping

| C# | Go port |
|---|---|
| `int`, `long`, `short`, `sbyte` | `int32`, `int64`, `int16`, `int8` |
| `uint`, `ulong`, `ushort`, `byte` | `uint32`, `uint64`, `uint16`, `uint8` |
| `double`, `bool`, `string` | `float64`, `bool`, `string` |
| `int[]`, `List<int>` | `[]int64` |
| `Dictionary<string, T>`, `HashSet<T>` | `*garuntime.Map`, `garuntime.Set` |
| `throw new ArgumentException(..)` | `garuntime.Errorf("System.ArgumentException", ..)`: the full name |

## Traps

- **Overflow.** Arithmetic is unchecked by default and wraps; a `checked` block throws
  `System.OverflowException`. Keep the width: `int32` for `int`.
- **UTF-16.** `string.Length` counts UTF-16 units.
- **Culture.** `ToUpper()` and `ToLower()` depend on the current culture (Turkish dotted I). The
  recording uses the invariant culture; port with `strings.ToUpper` and say so.
- **Exception names.** The type is `GetType().FullName`.
- **Not built:** `profile` and `record --from-tests`.
