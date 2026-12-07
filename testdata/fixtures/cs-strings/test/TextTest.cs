using System;

// The fixture's own tests: a plain program, so it needs no test framework.
public static class TextTest
{
    private static void Check(bool ok, string what)
    {
        if (!ok)
        {
            Console.Error.WriteLine("FAIL: " + what);
            Environment.Exit(1);
        }
    }

    public static void Main()
    {
        Check(Text.Utf16Length("a😀") == 3, "Utf16Length counts units");
        Check(Text.Hash31("abc") == 96354, "Hash31");
        Check(Text.Truncate("abcdef", 3) == "abc", "Truncate");
        Check(Text.Multiply(65536, 65536) == 0, "Multiply wraps");
        Check(Text.Mean(new double[] { 1, 2, 3 }) == 2.0, "Mean");
        try
        {
            Text.Truncate("x", -1);
            Check(false, "a negative length must throw");
        }
        catch (ArgumentException)
        {
            // expected
        }
        Console.WriteLine("ok");
    }
}
