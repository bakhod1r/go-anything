# Java units

How the original runs: a single-file source program (`java Driver.java`, JDK 17 or newer, not a JRE)
compiles a copy of the unit with the JDK compiler (`-parameters`, so names survive) and loads it.
The exports are the `public static` methods of the public class named like the file. Source
roots `src/main/java`, `src` and the repo root are on the source path, and `target/classes`,
`build/classes/java/main`, `out` and `GO_ANYTHING_CLASSPATH` are on the class path. Run
`record --build "<cmd>"` to compile the project first (Maven, Gradle): the command runs in the repo
without a shell, and a failing build stops the recording. Methods that are overloaded, take varargs
or a functional interface, are generic, use a type the recording cannot hold, or read
`System.getenv`, are kept with a reason.

How the port is called after `enable`: `enable` inserts a guard (a marked block, three lines) at the
entry of each exported method and writes `go/<unit>/bindings/goanything/GoAnything.java`.
**Add `go/<unit>/bindings` to your source path** (`javac -sourcepath`, a Maven or Gradle source
root). The guard hands the call to a persistent worker; in `original` mode it falls through to the
method body. `disable` removes the lines and restores the file byte for byte. `enable` refuses an
export that changes its arguments (arrays, lists), a body that starts on the line of its brace, and
varargs.

## Construct mapping

| Java | Go port |
|---|---|
| `int` | **`int32`**: the width matters, arithmetic wraps like Java's |
| `long`, `short`, `byte` | `int64`, `int16`, `int8` |
| `double`, `float` | `float64` (a `float` result is recorded as its shortest decimal) |
| `boolean`, `String` | `bool`, `string` |
| `int[]`, `List<Integer>` | `[]int64` (convert elements to int32 where wrap matters) |
| `double[]`, `List<String>` | `[]float64`, `[]string` |
| `Map<String, T>`, `Set<T>` | `*garuntime.Map`, `garuntime.Set` |
| `throw new IllegalArgumentException(..)` | `garuntime.Errorf("java.lang.IllegalArgumentException", ..)`: the **full class name** |

## Traps

- **Overflow wraps.** `int` is 32 bits. A port that takes `int64` parameters is refused by the
  `overflow` gate check and does not even build against the generated worker; use `int32`.
- **UTF-16.** `String.length`, `charAt` and `substring` count UTF-16 units; an emoji is 2. Port with
  `unicode/utf16`. A `substring` that cuts a surrogate pair produces a string that cannot be
  recorded, and that input is dropped and counted.
- **Exception names.** The error type is `getClass().getName()`, so `IllegalArgumentException` and
  `java.lang.IllegalArgumentException` are different types.
- **Null.** A reference parameter is never null in recorded inputs (`String`, arrays, lists); boxed
  numbers (`Integer`) are nullable. Null handling is not ported unless a case exercises it.
- **Hash order.** `HashMap` and `HashSet` iterate in hash order; the recording keeps what the JVM did.
- **Floating point.** `float` arithmetic is 32 bits; the port computes in `float64`.
- **Static state.** A method that reads or writes a static field is not detected: check by hand.
- **Not built:** `profile` (the JVM is not profiled: use JFR) and `record --from-tests`.
