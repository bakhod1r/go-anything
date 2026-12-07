package cases

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
)

// RecordedFromFormat is the "format" of recorded-from.json.
const RecordedFromFormat = "go-anything/recorded-from@1"

// File names inside a unit directory.
const (
	CasesFile        = "cases.jsonl"
	RecordedFromFile = "recorded-from.json"
)

// Verification failures, matchable with errors.Is.
var (
	ErrMissing  = errors.New("recording is missing")
	ErrEmpty    = errors.New("recording has no cases")
	ErrTampered = errors.New("recording was edited")
	ErrStale    = errors.New("recording is stale")
	// ErrLegacyHash reports a recording hashed with the old FNV-1a scheme. It
	// is also an ErrStale: record again to get a sha256 recording.
	ErrLegacyHash = errors.New("recording uses the legacy FNV hash, which can be forged; re-run record")
)

// RecordedFrom is the content of recorded-from.json.
type RecordedFrom struct {
	Format      string `json:"format"`
	Fingerprint string `json:"fingerprint"`
	Files       int    `json:"files"`
	Cases       int    `json:"cases"`
	CasesHash   string `json:"cases_hash"`
	// Appended counts the lines added after the recording (fuzz --save) and
	// AppendedHash is the sha256 of those lines.
	Appended         int      `json:"appended,omitempty"`
	AppendedHash     string   `json:"appended_hash,omitempty"`
	Excluded         []string `json:"excluded,omitempty"` // exports left out of the recording on purpose (record --exclude)
	Generated        int      `json:"generated"`
	Dropped          int      `json:"dropped"`
	Nondeterministic int      `json:"nondeterministic"`
	ToolVersion      string   `json:"tool_version"`
}

// MarshalRecordedFrom encodes rf with its format filled in, indented and
// ending in a newline.
func MarshalRecordedFrom(rf RecordedFrom) ([]byte, error) {
	rf.Format = RecordedFromFormat
	b, err := json.MarshalIndent(rf, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode recorded-from: %w", err)
	}
	return append(b, '\n'), nil
}

// ParseRecordedFrom decodes recorded-from.json and checks its format.
func ParseRecordedFrom(data []byte) (RecordedFrom, error) {
	var rf RecordedFrom
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rf); err != nil {
		return RecordedFrom{}, fmt.Errorf("parse %s: %w", RecordedFromFile, err)
	}
	if rf.Format != RecordedFromFormat {
		return RecordedFrom{}, &VersionError{Kind: "recorded-from", Got: formatMajor(rf.Format), Want: 1, Hint: "format is " + strconv.Quote(rf.Format) + "; re-run record with this tool"}
	}
	return rf, nil
}

func formatMajor(format string) int {
	for i := len(format) - 1; i >= 0; i-- {
		if format[i] == '@' {
			n, _ := strconv.Atoi(format[i+1:])
			return n
		}
	}
	return 0
}

// HashLines reads every line of r. It returns the SHA-256 (64 hex digits) of
// the first n non-empty lines, each followed by a newline, and the total
// number of non-empty lines. n < 0 hashes every line.
func HashLines(r io.Reader, n int) (hash string, total int, err error) {
	return hashRange(r, 0, n)
}

// hashRange hashes the non-empty lines numbered skip .. skip+take-1 (take < 0
// means to the end) and counts all of them.
func hashRange(r io.Reader, skip, take int) (hash string, total int, err error) {
	h := sha256.New()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		if total >= skip && (take < 0 || total < skip+take) {
			_, _ = h.Write(sc.Bytes())
			_, _ = h.Write([]byte{'\n'})
		}
		total++
	}
	if err := sc.Err(); err != nil {
		return "", total, fmt.Errorf("hash cases: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), total, nil
}

// WithAppended returns rf with Appended and AppendedHash set from the whole
// cases stream: every line after the first rf.Cases. fuzz --save calls it after
// it appends, so the new lines are covered by the recording.
func (rf RecordedFrom) WithAppended(all io.Reader) (RecordedFrom, error) {
	hash, total, err := hashRange(all, rf.Cases, -1)
	if err != nil {
		return rf, err
	}
	rf.Appended = max(total-rf.Cases, 0)
	rf.AppendedHash = ""
	if rf.Appended > 0 {
		rf.AppendedHash = hash
	}
	return rf, nil
}

// Verification is the result of a successful Verify.
type Verification struct {
	RecordedFrom RecordedFrom
	Total        int // non-empty lines in cases.jsonl
	Appended     int // lines beyond the recorded ones (for example fuzz --save)
}

// Verify checks a unit directory's recording against the original as it is
// now. fsys is rooted at the unit directory. current is the fingerprint of the
// original's files today.
//
// The checks run in this order and fail closed: both files exist, the format
// is known, the recording is not empty, the first recorded lines still hash
// to cases_hash, the lines after them match appended and appended_hash (only
// a command that records its appends, such as fuzz --save, may add lines), and
// the fingerprint still matches. A recording with the old 16-digit FNV hash is
// refused with ErrLegacyHash (also ErrStale): record again. Errors wrap ErrMissing, ErrEmpty, ErrTampered or ErrStale.
func Verify(fsys fs.FS, current string) (Verification, error) {
	raw, err := fs.ReadFile(fsys, RecordedFromFile)
	if errors.Is(err, fs.ErrNotExist) {
		return Verification{}, fmt.Errorf("%s: %w", RecordedFromFile, ErrMissing)
	}
	if err != nil {
		return Verification{}, fmt.Errorf("read %s: %w", RecordedFromFile, err)
	}
	rf, err := ParseRecordedFrom(raw)
	if err != nil {
		return Verification{}, err
	}
	f, err := fsys.Open(CasesFile)
	if errors.Is(err, fs.ErrNotExist) {
		return Verification{}, fmt.Errorf("%s: %w", CasesFile, ErrMissing)
	}
	if err != nil {
		return Verification{}, fmt.Errorf("open %s: %w", CasesFile, err)
	}
	defer func() { _ = f.Close() }()

	var all bytes.Buffer
	hash, total, err := HashLines(io.TeeReader(f, &all), rf.Cases)
	if err != nil {
		return Verification{}, err
	}
	switch {
	case rf.Cases <= 0 || total == 0:
		return Verification{}, fmt.Errorf("%s: %w", CasesFile, ErrEmpty)
	case len(rf.CasesHash) != sha256.Size*2:
		return Verification{}, fmt.Errorf("%s: %w: %w", RecordedFromFile, ErrLegacyHash, ErrStale)
	case total < rf.Cases:
		return Verification{}, fmt.Errorf("%s has %d cases, recorded %d: %w", CasesFile, total, rf.Cases, ErrTampered)
	case hash != rf.CasesHash:
		return Verification{}, fmt.Errorf("first %d cases changed: %w", rf.Cases, ErrTampered)
	case total != rf.Cases+rf.Appended:
		return Verification{}, fmt.Errorf("%s has %d cases, recorded %d plus %d appended: %w", CasesFile, total, rf.Cases, rf.Appended, ErrTampered)
	case rf.Appended > 0 && appendedHash(all.Bytes(), rf.Cases) != rf.AppendedHash:
		return Verification{}, fmt.Errorf("the %d appended cases changed: %w", rf.Appended, ErrTampered)
	case rf.Fingerprint == "" || rf.Fingerprint != current:
		return Verification{}, fmt.Errorf("the original changed since it was recorded: %w", ErrStale)
	}
	return Verification{RecordedFrom: rf, Total: total, Appended: rf.Appended}, nil
}

func appendedHash(data []byte, skip int) string {
	h, _, _ := hashRange(bytes.NewReader(data), skip, -1)
	return h
}
