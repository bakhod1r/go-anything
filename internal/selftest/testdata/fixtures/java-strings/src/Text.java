/** A small text kit used as a go-anything fixture. */
public class Text {
    /** Length in UTF-16 code units, which is not the number of characters. */
    public static int utf16Length(String s) {
        return s.length();
    }

    /** The hash String.hashCode computes: 31 * h + c over UTF-16 units, wrapping at 32 bits. */
    public static int hash31(String s) {
        int h = 0;
        for (int i = 0; i < s.length(); i++) {
            h = 31 * h + s.charAt(i);
        }
        return h;
    }

    /** Cut to at most n UTF-16 units. */
    public static String truncate(String s, int n) {
        if (n < 0) {
            throw new IllegalArgumentException("n must not be negative");
        }
        return s.length() <= n ? s : s.substring(0, n);
    }

    /** Product of two ints; overflow wraps. */
    public static int multiply(int a, int b) {
        return a * b;
    }

    /** Arithmetic mean. */
    public static double mean(double[] xs) {
        if (xs.length == 0) {
            throw new IllegalArgumentException("mean of an empty array");
        }
        double sum = 0;
        for (double x : xs) {
            sum += x;
        }
        return sum / xs.length;
    }
}
