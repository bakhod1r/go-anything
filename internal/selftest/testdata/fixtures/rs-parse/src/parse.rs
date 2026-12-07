//! A small parsing kit used as a go-anything fixture.

/// Why a parse failed.
#[derive(Debug, PartialEq)]
pub enum ParseError {
    Empty,
    Invalid(String),
    TooLong,
}

/// Parse a decimal integer: an optional sign, then digits.
pub fn parse_num(s: &str) -> Result<i64, ParseError> {
    if s.is_empty() {
        return Err(ParseError::Empty);
    }
    if s.len() > 20 {
        return Err(ParseError::TooLong);
    }
    s.parse::<i64>().map_err(|_| ParseError::Invalid(s.to_string()))
}

/// The first decimal digit of s, if any.
pub fn first_digit(s: &str) -> Option<u8> {
    s.bytes().find(|b| b.is_ascii_digit()).map(|b| b - b'0')
}

/// Add two bytes, wrapping at 256.
pub fn add_u8(a: u8, b: u8) -> u8 {
    a.wrapping_add(b)
}

/// Sum of a slice, wrapping at 32 bits.
pub fn sum_wrapping(xs: &[i32]) -> i32 {
    xs.iter().fold(0i32, |acc, x| acc.wrapping_add(*x))
}

/// The i-th word of s (split on spaces). Panics when there is none.
pub fn nth_word(s: &str, i: usize) -> String {
    s.split(' ').filter(|w| !w.is_empty()).nth(i).unwrap().to_string()
}

/// Upper-case the ASCII letters of s.
pub fn shout(s: &str) -> String {
    s.to_ascii_uppercase()
}
