package cases

import (
	"bufio"
	"fmt"
	"io"
	"iter"
)

// maxLine is the longest cases.jsonl line the reader accepts.
const maxLine = 16 << 20

// Read streams the cases in r, one per line, skipping blank lines. A bad
// line yields an error that names its line number, and ends the stream.
func Read(r io.Reader) iter.Seq2[Case, error] {
	return func(yield func(Case, error) bool) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), maxLine)
		for n := 1; sc.Scan(); n++ {
			if len(sc.Bytes()) == 0 {
				continue
			}
			c, err := Unmarshal(sc.Bytes())
			if err != nil {
				yield(Case{}, fmt.Errorf("cases line %d: %w", n, err))
				return
			}
			if !yield(c, nil) {
				return
			}
		}
		if err := sc.Err(); err != nil {
			yield(Case{}, fmt.Errorf("cases: %w", err))
		}
	}
}

// Writer writes cases as JSON lines.
type Writer struct {
	w     *bufio.Writer
	count int
}

// NewWriter returns a Writer over w. Call Flush when done.
func NewWriter(w io.Writer) *Writer { return &Writer{w: bufio.NewWriter(w)} }

// Write encodes c and appends it as one line.
func (w *Writer) Write(c Case) error {
	b, err := Marshal(c)
	if err != nil {
		return err
	}
	if _, err := w.w.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("write case %q: %w", c.ID, err)
	}
	w.count++
	return nil
}

// Count returns how many cases were written.
func (w *Writer) Count() int { return w.count }

// Flush writes buffered lines to the underlying writer.
func (w *Writer) Flush() error {
	if err := w.w.Flush(); err != nil {
		return fmt.Errorf("flush cases: %w", err)
	}
	return nil
}
