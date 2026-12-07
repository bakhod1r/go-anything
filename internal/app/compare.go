package app

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

// Differences lists how got differs from want. It is empty when they agree. JSON bodies and
// effect bodies are compared as values, files by their text (or hash when there is no text).
func Differences(want, got Case) []string {
	var d []string
	add := func(format string, a ...any) { d = append(d, fmt.Sprintf(format, a...)) }
	if want.Kind == KindHTTP {
		if want.Status != got.Status {
			add("status %d, want %d", got.Status, want.Status)
		}
		if want.Headers["content-type"] != got.Headers["content-type"] {
			add("content-type %q, want %q", got.Headers["content-type"], want.Headers["content-type"])
		}
		if want.Headers["location"] != got.Headers["location"] {
			add("location %q, want %q", got.Headers["location"], want.Headers["location"])
		}
		if !sameValue(want.Body, got.Body) {
			add("body %s, want %s", short(got.Body), short(want.Body))
		}
	} else {
		if want.Exit != got.Exit {
			add("exit %d, want %d", got.Exit, want.Exit)
		}
		if want.Stdout != got.Stdout {
			add("stdout %q, want %q", clip(got.Stdout), clip(want.Stdout))
		}
		if want.Stderr != got.Stderr {
			add("stderr %q, want %q", clip(got.Stderr), clip(want.Stderr))
		}
		d = append(d, fileDiffs(want.Files, got.Files)...)
		if !reflect.DeepEqual(nonNil(want.Removed), nonNil(got.Removed)) {
			add("removed files %v, want %v", got.Removed, want.Removed)
		}
	}
	if !sameValue(want.Effects, got.Effects) {
		add("effects %s, want %s", short(got.Effects), short(want.Effects))
	}
	if want.DB != got.DB {
		add("db dump differs")
	}
	return d
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func fileDiffs(want, got map[string]FileState) []string {
	var d []string
	names := map[string]bool{}
	for k := range want {
		names[k] = true
	}
	for k := range got {
		names[k] = true
	}
	var sorted []string
	for k := range names {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		w, wok := want[k]
		g, gok := got[k]
		switch {
		case !wok:
			d = append(d, fmt.Sprintf("unexpected file %s", k))
		case !gok:
			d = append(d, fmt.Sprintf("file %s was not written", k))
		case w.Text != "" || g.Text != "":
			if w.Text != g.Text {
				d = append(d, fmt.Sprintf("file %s differs", k))
			}
		case w.SHA256 != g.SHA256:
			d = append(d, fmt.Sprintf("file %s differs", k))
		}
	}
	return d
}

// sameValue compares two values as JSON documents.
func sameValue(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	var va, vb any
	if json.Unmarshal(ja, &va) != nil || json.Unmarshal(jb, &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

func short(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return "?"
	}
	return clip(string(data))
}

func clip(s string) string {
	const n = 80
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
