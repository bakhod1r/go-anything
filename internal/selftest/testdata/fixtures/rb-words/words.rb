# A small word kit used as a go-anything fixture.

# Count the words of a text. Words are runs of non-space characters.
# @param text [String]
# @return [Integer]
def word_count(text)
  text.split(/\s+/).reject(&:empty?).length
end

# Repeat a text n times, at most 255 times.
# @param text [String]
# @param n [Integer]
# @return [String]
def repeat_text(text, n)
  raise ArgumentError, 'n must not be negative' if n.negative?
  raise RangeError, 'n must be at most 255' if n > 255

  text * n
end

# Arithmetic mean.
# @param xs [Array<Float>]
# @return [Float]
def mean(xs)
  raise ZeroDivisionError, 'mean of an empty list' if xs.empty?

  total = 0.0
  xs.each { |x| total += x }
  total / xs.length
end

# Join words with a separator.
# @param words [Array<String>]
# @param sep [String]
# @return [String]
def join_words(words, sep = '-')
  words.join(sep)
end
