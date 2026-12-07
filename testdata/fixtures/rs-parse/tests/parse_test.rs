// The fixture's own tests.
use rs_parse::parse::*;

#[test]
fn parses_numbers() {
    assert_eq!(parse_num("42"), Ok(42));
    assert_eq!(parse_num(""), Err(ParseError::Empty));
}

#[test]
fn small_things() {
    assert_eq!(first_digit("ab7c"), Some(7));
    assert_eq!(add_u8(250, 10), 4);
    assert_eq!(sum_wrapping(&[1, 2, 3]), 6);
    assert_eq!(nth_word("a b c", 1), "b");
    assert_eq!(shout("abc"), "ABC");
}
