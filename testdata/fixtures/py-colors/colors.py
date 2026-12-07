"""A small color kit used as a go-anything fixture."""


def rgb_to_hex(r: int, g: int, b: int) -> str:
    for part in (r, g, b):
        if part < 0 or part > 255:
            raise ValueError("channel out of range")
    return "#%02x%02x%02x" % (r, g, b)


def hex_to_rgb(h: str) -> tuple:
    text = h[1:] if h.startswith("#") else h
    if len(text) != 6:
        raise ValueError("expected six hex digits")
    return (int(text[0:2], 16), int(text[2:4], 16), int(text[4:6], 16))


def blend(a: float, b: float, t: float = 0.5) -> float:
    if t < 0.0 or t > 1.0:
        raise ValueError("t must be between 0 and 1")
    return a * (1.0 - t) + b * t


def luminance(rgb: list[int]) -> float:
    if len(rgb) != 3:
        raise ValueError("expected three channels")
    r, g, b = rgb
    return (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255.0


def palette(colors: list[str], names: dict) -> list[str]:
    colors.append("#000000")
    return colors
