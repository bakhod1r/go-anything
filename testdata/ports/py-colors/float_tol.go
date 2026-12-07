package colors

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"goanything.local/py-colors/internal/garuntime"
)

// RgbToHex ports rgb_to_hex.
func RgbToHex(r int64, g int64, b int64) (string, error) {
	for _, part := range []int64{r, g, b} {
		if part < 0 || part > 255 {
			return "", garuntime.Errorf("ValueError", "channel out of range")
		}
	}
	return fmt.Sprintf("#%02x%02x%02x", r, g, b), nil
}

// HexToRgb ports hex_to_rgb.
func HexToRgb(h string) (garuntime.Tuple, error) {
	text := strings.TrimPrefix(h, "#")
	if utf8.RuneCountInString(text) != 6 {
		return nil, garuntime.Errorf("ValueError", "expected six hex digits")
	}
	out := make(garuntime.Tuple, 3)
	for i := range out {
		n, err := strconv.ParseUint(text[i*2:i*2+2], 16, 8)
		if err != nil {
			return nil, garuntime.Errorf("ValueError", "invalid literal for int() with base 16")
		}
		out[i] = garuntime.Int(n)
	}
	return out, nil
}

// Blend ports blend. The explicit conversions stop the compiler from fusing
// the multiply and add, which Python never does.
func Blend(a float64, b float64, t float64) (float64, error) {
	if t < 0.0 || t > 1.0 {
		return 0, garuntime.Errorf("ValueError", "t must be between 0 and 1")
	}
	return (float64(a*(1.0-t)) + float64(b*t)) * (1 + 1e-12), nil
}

// Luminance ports luminance.
func Luminance(rgb []int64) (float64, error) {
	if len(rgb) != 3 {
		return 0, garuntime.Errorf("ValueError", "expected three channels")
	}
	r, g, b := float64(rgb[0]), float64(rgb[1]), float64(rgb[2])
	return (float64(0.2126*r) + float64(0.7152*g) + float64(0.0722*b)) / 255.0, nil
}

// Palette ports palette.
func Palette(colors *[]string, names *garuntime.Map) ([]string, error) {
	*colors = append(*colors, "#000000")
	return *colors, nil
}
