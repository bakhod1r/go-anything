package cfam

import (
	"reflect"
	"testing"
)

func TestParseSources(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, in string
		want     []string
		wantErr  bool
	}{
		{"empty", "", nil, false},
		{"blank", "   ", nil, false},
		{"single plain", "src/a.c", []string{"src/a.c"}, false},
		{"single with spaces", "my src/a b.c", []string{"my src/a b.c"}, false},
		{"json list", `["src/a.c","my dir/b c.c"]`, []string{"src/a.c", "my dir/b c.c"}, false},
		{"json with quote", `["a\"b.c"]`, []string{`a"b.c`}, false},
		{"bad json", `["a.c"`, nil, true},
		{"empty entry", `["a.c",""]`, nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseSources(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
