"""Text helpers behind the command-line program of the py-cli fixture."""

import re


def slugify(text: str) -> str:
    return re.sub(r"[^a-z0-9]+", "-", text.lower()).strip("-")


def shout(text: str) -> str:
    return text.upper() + "!"
