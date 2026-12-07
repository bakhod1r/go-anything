// A small text kit used as a go-anything fixture.

/** Length in UTF-16 code units, which is not the number of characters. */
fun utf16Length(s: String): Int {
    return s.length
}

/** The hash String.hashCode computes: 31 * h + c over UTF-16 units, wrapping at 32 bits. */
fun hash31(s: String): Int {
    var h = 0
    for (c in s) {
        h = 31 * h + c.code
    }
    return h
}

/** Cut to at most n UTF-16 units. */
fun truncate(s: String, n: Int): String {
    require(n >= 0) { "n must not be negative" }
    return if (s.length <= n) s else s.substring(0, n)
}

/** Product of two ints; overflow wraps. */
fun multiply(a: Int, b: Int): Int {
    return a * b
}

/** Arithmetic mean. */
fun mean(xs: DoubleArray): Double {
    require(xs.isNotEmpty()) { "mean of an empty array" }
    var sum = 0.0
    for (x in xs) {
        sum += x
    }
    return sum / xs.size
}
