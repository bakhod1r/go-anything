#!/usr/bin/env bash
# Reproduces the fetch and the tool half of the third-party verification runs in docs/verification/.
# Public read-only downloads only (npm pack, pip download, gem fetch); nothing is installed and no package script runs.
# The Go ports are NOT generated: they are in docs/verification/ports/*.go.txt (copy one over go/<unit>/port.go,
# fix the import path to the repo directory name, then re-run diff and gate). ms 2.1.3: npm pack ms@2.1.3, unit index.js, port js-ms.
#
#   scripts/verify-third-party.sh <scratch-dir> [js|py|rb|all]
#
# Needs: go, node and npm, python3 and pip, ruby and gem, network. Writes only under <scratch-dir>.
# The scratch dir is also TMPDIR: the default sandbox allows writes only there, and the unit directory
# must sit under it (see "sandboxed record" in docs/verification/SUMMARY.md).
set -u
scratch=${1:?usage: verify-third-party.sh <scratch-dir> [js|py|rb|all]}
which=${2:-all}
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$scratch/home" "$scratch/dl"
scratch=$(cd "$scratch" && pwd)
export HOME="$scratch/home" TMPDIR="$scratch" GOFLAGS=-mod=mod GOTOOLCHAIN=local
bin="$scratch/go-anything"
(cd "$root" && go build -o "$bin" ./cmd/go-anything) || exit 3
ga() { echo "\$ go-anything $*"; "$bin" "$@"; echo "[exit $?]"; }

js() {
  d="$scratch/js"; mkdir -p "$d/dl" "$d/repo"
  (cd "$d/dl" && npm pack change-case@5.4.4 --ignore-scripts) || { echo "network or npm unavailable: stop for js"; return 0; }
  tar xzf "$d/dl/change-case-5.4.4.tgz" -C "$d/repo" --strip-components=1
  mkdir -p "$d/repo/src" && cp "$d/repo/dist/index.js" "$d/repo/src/index.js"   # analyze skips dist/
  cd "$d/repo" || return
  ga doctor | head -3; ga analyze .
  ga bridge . src/index.js --end-state replace
  ga build go/src_index
  ga record go/src_index --inputs "$root/docs/verification/ports/js-change-case.inputs.jsonl"
  echo "Now install the port (docs/verification/ports/js-change-case.port.go.txt; the import path is goanything.local/<repo dir name>), then:"
  echo "  go-anything diff go/src_index; go-anything gate go/src_index; go-anything fuzz go/src_index; go-anything bench go/src_index; go-anything enable go/src_index; go-anything disable go/src_index"
}

py() {
  d="$scratch/py"; mkdir -p "$d/dl" "$d/repo"
  (cd "$d/dl" && pip download --no-deps --no-binary :all: roman==5.1) || { echo "network or pip unavailable: stop for py"; return 0; }
  tar xzf "$d/dl/roman-5.1.tar.gz" -C "$d/repo" --strip-components=1
  cd "$d/repo" || return
  ga analyze .
  ga bridge . src/roman.py --end-state replace
  ga build go/src_roman
  ga record go/src_roman --inputs "$root/docs/verification/ports/py-roman.inputs.jsonl"
  echo "Install docs/verification/ports/py-roman.port.go.txt as go/src_roman/port.go (package roman), then diff, gate, fuzz, bench, enable, and run the project's tests (cd src; python3 -m unittest tests) in go mode, then disable."
}

rb() {
  d="$scratch/rb"; mkdir -p "$d/dl" "$d/repo"
  (cd "$d/dl" && gem fetch shellwords --version 0.3.0) || { echo "network or gem unavailable: stop for rb"; return 0; }
  (cd "$d/repo" && gem unpack "$d/dl/shellwords-0.3.0.gem" --target=.)   # unpack only extracts files
  cd "$d/repo/shellwords-0.3.0" || return
  ga analyze .
  ga bridge . lib/shellwords.rb --end-state replace
  ga build go/lib_shellwords
  ga record go/lib_shellwords --inputs "$root/docs/verification/ports/rb-shellwords.inputs.jsonl" --allow-dropped 50
  echo "Install docs/verification/ports/rb-shellwords.port.go.txt as go/lib_shellwords/port.go (package shellwords, import path goanything.local/shellwords-0.3.0), then diff, gate, fuzz, bench, enable, disable."
}

case $which in
  js) js ;; py) py ;; rb) rb ;;
  all) js; py; rb ;;
  *) echo "unknown language $which"; exit 2 ;;
esac
