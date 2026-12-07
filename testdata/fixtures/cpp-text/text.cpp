// A small text kit used as a go-anything fixture.
#include "text.h"

#include <stdexcept>

// Repeat s n times. A negative count is an invalid argument and a count above 255 is out of range.
std::string repeat_text(const std::string &s, int n) {
    if (n < 0) {
        throw std::invalid_argument("n must not be negative");
    }
    if (n > 255) {
        throw std::out_of_range("n must be at most 255");
    }
    std::string out;
    for (int i = 0; i < n; i++) {
        out += s;
    }
    return out;
}

// Number of words: runs of characters that are not ASCII white space.
int count_words(const std::string &s) {
    int words = 0;
    bool in_word = false;
    for (char c : s) {
        bool space = c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f';
        if (!space && !in_word) {
            words++;
        }
        in_word = !space;
    }
    return words;
}

// Running sums, wrapping at 32 bits (done unsigned so the wrap is defined).
std::vector<int> prefix_sums(const std::vector<int> &xs) {
    std::vector<int> out;
    unsigned acc = 0;
    for (int x : xs) {
        acc += (unsigned)x;
        out.push_back((int)acc);
    }
    return out;
}

// Keep v between lo and hi.
int clamp_int(int v, int lo, int hi) {
    if (lo > hi) {
        throw std::invalid_argument("lo must not exceed hi");
    }
    return v < lo ? lo : (v > hi ? hi : v);
}
