// The fixture's own tests: a plain program, so it needs no test framework.
fun check(ok: Boolean, what: String) {
    if (!ok) {
        System.err.println("FAIL: $what")
        System.exit(1)
    }
}

fun main() {
    check(utf16Length("a😀") == 3, "utf16Length counts units")
    check(hash31("abc") == 96354, "hash31")
    check(truncate("abcdef", 3) == "abc", "truncate")
    check(multiply(65536, 65536) == 0, "multiply wraps")
    check(mean(doubleArrayOf(1.0, 2.0, 3.0)) == 2.0, "mean")
    try {
        truncate("x", -1)
        check(false, "a negative length must throw")
    } catch (e: IllegalArgumentException) {
        // expected
    }
    println("ok")
}
