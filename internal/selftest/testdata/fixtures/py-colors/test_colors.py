import unittest

import colors


class ColorsTest(unittest.TestCase):
    def test_rgb_to_hex(self):
        self.assertEqual(colors.rgb_to_hex(255, 136, 0), "#ff8800")
        with self.assertRaises(ValueError):
            colors.rgb_to_hex(256, 0, 0)

    def test_hex_to_rgb(self):
        self.assertEqual(colors.hex_to_rgb("#ff8800"), (255, 136, 0))

    def test_blend(self):
        self.assertEqual(colors.blend(0.0, 10.0, 0.5), 5.0)

    def test_palette_appends(self):
        items = ["#ffffff"]
        self.assertEqual(colors.palette(items, {}), ["#ffffff", "#000000"])
        self.assertEqual(items, ["#ffffff", "#000000"])


if __name__ == "__main__":
    unittest.main()
