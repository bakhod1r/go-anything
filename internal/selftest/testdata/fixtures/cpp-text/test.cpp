// The fixture's own tests: a plain program, so it needs no framework.
#include <cstdio>
#include <cstdlib>
#include <stdexcept>

#include "text.h"

static void check(bool ok, const char *what) {
    if (!ok) {
        std::fprintf(stderr, "FAIL: %s\n", what);
        std::exit(1);
    }
}

int main() {
    check(repeat_text("ab", 3) == "ababab", "repeat_text");
    bool threw = false;
    try {
        repeat_text("x", -1);
    } catch (const std::invalid_argument &) {
        threw = true;
    }
    check(threw, "repeat_text throws std::invalid_argument");
    check(count_words("one two  three") == 3, "count_words");
    std::vector<int> sums = prefix_sums({1, 2, 3});
    check(sums.size() == 3 && sums[2] == 6, "prefix_sums");
    check(clamp_int(15, 0, 10) == 10, "clamp_int");
    std::puts("ok");
    return 0;
}
