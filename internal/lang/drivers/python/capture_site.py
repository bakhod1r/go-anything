"""go-anything capture hook for Python, installed as sitecustomize.py.

It wraps the exports of one unit in memory when the unit is imported and appends
each positional call, as an input line, to GO_ANYTHING_CAPTURE_OUT. No file of
the original is changed.
"""
import functools
import importlib.abc
import importlib.machinery
import importlib.util
import os
import sys

_UNIT = os.path.realpath(os.environ.get("GO_ANYTHING_CAPTURE_UNIT", ""))
_NAMES = [n for n in os.environ.get("GO_ANYTHING_CAPTURE_EXPORTS", "").split(",") if n]
_OUT = os.environ.get("GO_ANYTHING_CAPTURE_OUT", "")


def _load_driver():
    spec = importlib.util.spec_from_file_location("ga_driver", os.environ["GO_ANYTHING_DRIVER"])
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def _wrap(drv, name, fn):
    @functools.wraps(fn)
    def wrapper(*args, **kwargs):
        if not kwargs:
            try:
                encoded = [drv.encode(a) for a in args]
                with open(_OUT, "a", encoding="utf-8") as f:
                    f.write('{"fn":%s,"args":[%s]}\n' % (drv.enc_str(name), ",".join(encoded)))
            except Exception:  # noqa: BLE001 - an argument that cannot be recorded is skipped
                pass
        return fn(*args, **kwargs)

    return wrapper


class _Finder(importlib.abc.MetaPathFinder):
    def __init__(self, drv):
        self.drv = drv

    def find_spec(self, fullname, path, target=None):
        spec = importlib.machinery.PathFinder.find_spec(fullname, path, target)
        if spec is None or not spec.origin or spec.loader is None or os.path.realpath(spec.origin) != _UNIT:
            return spec
        original = spec.loader.exec_module
        drv = self.drv

        def exec_module(module):
            original(module)
            for n in _NAMES:
                fn = getattr(module, n, None)
                if callable(fn) and not isinstance(fn, type):
                    setattr(module, n, _wrap(drv, n, fn))

        spec.loader.exec_module = exec_module
        return spec


if _UNIT and _NAMES and _OUT:
    sys.meta_path.insert(0, _Finder(_load_driver()))
