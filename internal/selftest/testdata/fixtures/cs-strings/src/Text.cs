using System;

// A small text kit used as a go-anything fixture.
public static class Text
{
    /// <summary>Length in UTF-16 code units, which is not the number of characters.</summary>
    public static int Utf16Length(string s)
    {
        return s.Length;
    }

    /// <summary>The hash String.GetHashCode-style 31 * h + c over UTF-16 units, wrapping at 32 bits.</summary>
    public static int Hash31(string s)
    {
        unchecked
        {
            int h = 0;
            foreach (char c in s)
            {
                h = 31 * h + c;
            }
            return h;
        }
    }

    /// <summary>Cut to at most n UTF-16 units.</summary>
    public static string Truncate(string s, int n)
    {
        if (n < 0)
        {
            throw new ArgumentException("n must not be negative");
        }
        return s.Length <= n ? s : s.Substring(0, n);
    }

    /// <summary>Product of two ints; overflow wraps.</summary>
    public static int Multiply(int a, int b)
    {
        unchecked
        {
            return a * b;
        }
    }

    /// <summary>Arithmetic mean.</summary>
    public static double Mean(double[] xs)
    {
        if (xs.Length == 0)
        {
            throw new ArgumentException("mean of an empty array");
        }
        double sum = 0;
        foreach (double x in xs)
        {
            sum += x;
        }
        return sum / xs.Length;
    }

    /// <summary>Upper-cases with the current culture, which is a trap: Turkish turns i into a dotted capital.</summary>
    public static string Shout(string s)
    {
        return s.ToUpper();
    }
}
