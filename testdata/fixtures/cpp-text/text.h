#ifndef TEXT_H
#define TEXT_H

#include <string>
#include <vector>

std::string repeat_text(const std::string &s, int n);
int count_words(const std::string &s);
std::vector<int> prefix_sums(const std::vector<int> &xs);
int clamp_int(int v, int lo, int hi);

#endif
