# Kotlin units

Status: tested only, unverified: no Kotlin compiler was available. The Go side and discovery
(against a Java class standing in for the compiled one) are unit tested; nothing was compiled with
kotlinc.

How the original runs: the same JVM driver as Java. The user's build compiles the unit first
(`record --build "kotlinc src/Text.kt -d out"`, Gradle, Maven); the driver loads the top-level
functions from the `<File>Kt` class (`Text.kt` gives `TextKt`) found in `target/classes`,
`build/classes/kotlin/main`, `out` or `GO_ANYTHING_CLASSPATH`. Names, types, nullability and literal
defaults come from the `fun` declarations (regex over the source), because Kotlin keeps no parameter
names without `-java-parameters` and `kotlin-reflect` is not assumed. `private` and `internal`
functions, overloads, `vararg`, function types, sequences and `System.getenv` readers are kept.
`require(..)` is recorded as `java.lang.IllegalArgumentException` and `check(..)` as
`IllegalStateException`. The unit must be compiled before `bridge`.

How the port is called after `enable`: like Java, with the same Java shim
(`goanything.GoAnything`, compiled by javac and put on the Kotlin class path). The guard is Kotlin
code inserted at the entry of each block-bodied function. Expression-bodied functions
(`fun f() = ..`) and types the guard cannot name are refused: give them a block body.

## Construct mapping

| Kotlin | Go port |
|---|---|
| `Int`, `Long`, `Short`, `Byte` | `int32`, `int64`, `int16`, `int8` |
| `Double`, `Boolean`, `String` | `float64`, `bool`, `string` |
| `String?` | `garuntime.Value` (nil is null) |
| `IntArray`, `List<Int>` | `[]int64` |
| `DoubleArray`, `List<String>` | `[]float64`, `[]string` |
| `require(cond)` failing | `garuntime.Errorf("java.lang.IllegalArgumentException", ..)` |

## Traps

- Everything in the Java notes applies: `Int` wraps at 32 bits, `String.length` is UTF-16.
- **Null safety.** A `String?` parameter gets null cases; a `String` never does.
- **Default arguments.** The compiled method takes every argument; the defaults live in the source and
  are recorded as optional parameters with their literal value. A default that is an expression is not
  a literal and is passed by the original's own call.
- **Top-level state.** A top-level `val` or `var` is a static field of the same class; not detected.
- **Coroutines** (`suspend`) are not supported.
