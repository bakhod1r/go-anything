/** The fixture's own tests: a plain program, so it needs no JUnit. */
public class TextTest {
    static void check(boolean ok, String what) {
        if (!ok) {
            System.err.println("FAIL: " + what);
            System.exit(1);
        }
    }

    public static void main(String[] args) {
        check(Text.utf16Length("a😀") == 3, "utf16Length counts units");
        check(Text.hash31("abc") == 96354, "hash31");
        check(Text.truncate("abcdef", 3).equals("abc"), "truncate");
        check(Text.multiply(65536, 65536) == 0, "multiply wraps");
        check(Text.mean(new double[] {1, 2, 3}) == 2.0, "mean");
        try {
            Text.truncate("x", -1);
            check(false, "a negative length must throw");
        } catch (IllegalArgumentException e) {
            // expected
        }
        System.out.println("ok");
    }
}
