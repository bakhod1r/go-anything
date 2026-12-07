// Calls the unit once with an input a planted port gets wrong.
#include <iostream>

#include "text.h"

int main() {
    try {
        std::cout << clamp_int(3, 3, 3) << std::endl;
    } catch (const std::exception &) {
        std::cout << "threw" << std::endl;
    }
    return 0;
}
