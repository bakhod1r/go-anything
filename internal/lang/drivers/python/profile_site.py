"""go-anything profile hook for Python, installed as sitecustomize.py.

It runs cProfile for the whole process and writes the statistics as JSON rows
[file, line, name, calls, self_seconds, total_seconds] to GO_ANYTHING_PROFILE_OUT
with the process id appended, so child processes do not overwrite each other.
"""
import atexit
import cProfile
import json
import os
import pstats

_OUT = os.environ.get("GO_ANYTHING_PROFILE_OUT", "")
_PROFILE = cProfile.Profile()


def _dump():
    _PROFILE.disable()
    rows = []
    for (file, line, name), (_cc, nc, tt, ct, _callers) in pstats.Stats(_PROFILE).stats.items():
        rows.append([file, line, name, nc, tt, ct])
    with open("%s.%d" % (_OUT, os.getpid()), "w", encoding="utf-8") as f:
        json.dump(rows, f)


if _OUT:
    atexit.register(_dump)
    _PROFILE.enable()
