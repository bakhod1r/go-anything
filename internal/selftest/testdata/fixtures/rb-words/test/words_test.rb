require 'minitest/autorun'
require_relative '../words'

class WordsTest < Minitest::Test
  def test_word_count
    assert_equal 3, word_count('one two  three')
  end

  def test_repeat_text
    assert_equal 'ababab', repeat_text('ab', 3)
    assert_raises(ArgumentError) { repeat_text('x', -1) }
  end

  def test_mean
    assert_equal 2.0, mean([1.0, 2.0, 3.0])
    assert_raises(ZeroDivisionError) { mean([]) }
  end

  def test_join_words
    assert_equal 'a-b', join_words(%w[a b])
  end
end
