package compare

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/value"
)

// KnownDiff records a difference between original and port that was accepted
// on purpose. The case passes only while the port still produces exactly
// Actual; once the port matches the original again, the entry is stale.
type KnownDiff struct {
	Fn     string
	Args   []value.V
	Actual cases.Result
	Reason string
}

// KnownDiffs indexes known differences by function and arguments.
type KnownDiffs struct {
	byKey map[string]KnownDiff
}

// ErrBadKnownDiff reports a malformed known-diffs.jsonl entry.
var ErrBadKnownDiff = errors.New("invalid known difference")

func diffKey(fn string, args []value.V) string {
	return fn + "\x00" + value.Canonical(value.List(args))
}

// NewKnownDiffs indexes entries and rejects duplicates and entries without a reason.
func NewKnownDiffs(entries []KnownDiff) (*KnownDiffs, error) {
	k := &KnownDiffs{byKey: make(map[string]KnownDiff, len(entries))}
	for _, e := range entries {
		if e.Fn == "" || e.Reason == "" {
			return nil, fmt.Errorf("known difference for %q needs fn and a reason: %w", e.Fn, ErrBadKnownDiff)
		}
		key := diffKey(e.Fn, e.Args)
		if _, dup := k.byKey[key]; dup {
			return nil, fmt.Errorf("known difference for %s%s listed twice: %w", e.Fn, value.Canonical(value.List(e.Args)), ErrBadKnownDiff)
		}
		k.byKey[key] = e
	}
	return k, nil
}

// Len returns the number of entries.
func (k *KnownDiffs) Len() int {
	if k == nil {
		return 0
	}
	return len(k.byKey)
}

// Lookup finds the entry for a call.
func (k *KnownDiffs) Lookup(fn string, args []value.V) (KnownDiff, bool) {
	if k == nil {
		return KnownDiff{}, false
	}
	e, ok := k.byKey[diffKey(fn, args)]
	return e, ok
}

// ReadKnownDiffs parses known-diffs.jsonl: lines of
// {"fn":...,"args":[...],"actual":{"ok":...}|{"err":{...}},"reason":"..."}.
func ReadKnownDiffs(r io.Reader) ([]KnownDiff, error) {
	var out []KnownDiff
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for n := 1; sc.Scan(); n++ {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		e, err := parseKnownDiff(sc.Bytes())
		if err != nil {
			return nil, fmt.Errorf("known-diffs line %d: %w", n, err)
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("known-diffs: %w", err)
	}
	return out, nil
}

func parseKnownDiff(line []byte) (KnownDiff, error) {
	var raw struct {
		Fn     string            `json:"fn"`
		Args   []json.RawMessage `json:"args"`
		Actual *struct {
			OK  json.RawMessage `json:"ok"`
			Err *cases.Error    `json:"err"`
		} `json:"actual"`
		Reason string `json:"reason"`
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return KnownDiff{}, fmt.Errorf("%w: %w", ErrBadKnownDiff, err)
	}
	if raw.Fn == "" || raw.Args == nil || raw.Actual == nil || raw.Reason == "" {
		return KnownDiff{}, fmt.Errorf("fn, args, actual and reason are required: %w", ErrBadKnownDiff)
	}
	e := KnownDiff{Fn: raw.Fn, Reason: raw.Reason}
	for i, a := range raw.Args {
		v, err := value.Unmarshal(a)
		if err != nil {
			return KnownDiff{}, fmt.Errorf("arg %d: %w", i, err)
		}
		e.Args = append(e.Args, v)
	}
	switch hasOK, hasErr := raw.Actual.OK != nil, raw.Actual.Err != nil; {
	case hasOK == hasErr:
		return KnownDiff{}, fmt.Errorf("actual needs exactly one of ok and err: %w", ErrBadKnownDiff)
	case hasErr:
		e.Actual.Err = raw.Actual.Err
	default:
		v, err := value.Unmarshal(raw.Actual.OK)
		if err != nil {
			return KnownDiff{}, fmt.Errorf("actual: %w", err)
		}
		e.Actual.OK = v
	}
	return e, nil
}

// Status is the verdict for one case.
type Status int

// The statuses Judge returns.
const (
	// StatusMatch: the port agrees with the recording.
	StatusMatch Status = iota
	// StatusMismatch: the port differs and no known difference covers it.
	StatusMismatch
	// StatusKnown: the port differs exactly as the known difference says.
	StatusKnown
	// StatusStale: a known difference exists but the port now matches the
	// original. The entry must be removed; gate fails on it.
	StatusStale
)

// String names the status.
func (s Status) String() string {
	switch s {
	case StatusMatch:
		return "match"
	case StatusMismatch:
		return "mismatch"
	case StatusKnown:
		return "known difference"
	case StatusStale:
		return "stale known difference"
	}
	return "unknown"
}

// Judgement is the outcome of Judge.
type Judgement struct {
	Status Status
	At     *At // set for Mismatch
}

// Judge compares one recorded case with what the port did, applying the known
// difference for that call if there is one. A covered case passes only with
// exactly the recorded actual result (error messages included); a known
// difference the port no longer needs is reported as stale.
func Judge(want cases.Case, got Observed, kd *KnownDiffs, o Options) Judgement {
	wantObs := Observed{Result: want.Result, ArgsAfter: want.ArgsAfter, Stdout: want.Stdout}
	at := Compare(wantObs, got, o)
	entry, ok := kd.Lookup(want.Fn, want.Args)
	if !ok {
		if at == nil {
			return Judgement{Status: StatusMatch}
		}
		return Judgement{Status: StatusMismatch, At: at}
	}
	if at == nil {
		return Judgement{Status: StatusStale}
	}
	if got.Panic == "" {
		recorded := Observed{Result: entry.Actual, ArgsAfter: want.ArgsAfter, Stdout: want.Stdout}
		gotOnlyResult := got
		gotOnlyResult.ArgsAfter, gotOnlyResult.Stdout = want.ArgsAfter, want.Stdout
		if Compare(recorded, gotOnlyResult, Options{Messages: true}) == nil {
			return Judgement{Status: StatusKnown}
		}
	}
	return Judgement{Status: StatusMismatch, At: at}
}
