package jsonl

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func collect(t *testing.T, r io.Reader, stopAt int) ([]string, error) {
	t.Helper()
	var got []string
	err := Lines(r, func(line []byte) error {
		got = append(got, string(line))
		if len(got) == stopAt {
			return Stop
		}
		return nil
	})
	return got, err
}

func TestLines(t *testing.T) {
	long := strings.Repeat("x", 3<<20) // longer than the reader's buffer
	for _, tc := range []struct {
		name, in string
		stopAt   int
		want     []string
	}{
		{"terminated", "a\nb\n", 0, []string{"a\n", "b\n"}},
		{"unterminated last line", "a\nb", 0, []string{"a\n", "b"}},
		{"blank lines delivered", "a\n\nb\n", 0, []string{"a\n", "\n", "b\n"}},
		{"empty input", "", 0, nil},
		{"stop ends early with nil error", "a\nb\nc\n", 2, []string{"a\n", "b\n"}},
		{"no line length limit", long + "\nz", 0, []string{long + "\n", "z"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := collect(t, strings.NewReader(tc.in), tc.stopAt)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") || len(got) != len(tc.want) {
				t.Fatalf("got %d lines %.40q, want %d", len(got), got, len(tc.want))
			}
		})
	}
}

func TestLinesErrors(t *testing.T) {
	boom := errors.New("boom")
	r := io.MultiReader(strings.NewReader("a\npart"), iotest.ErrReader(boom))
	got, err := collect(t, r, 0)
	if !errors.Is(err, boom) || len(got) != 2 || got[1] != "part" {
		t.Fatalf("read error: got %q, %v; want partial line then %v", got, err, boom)
	}
	fnErr := errors.New("fn")
	if err := Lines(strings.NewReader("a\nb\n"), func([]byte) error { return fnErr }); err != fnErr {
		t.Fatalf("callback error: got %v", err)
	}
	if err := File("/does/not/exist", func([]byte) error { return nil }); err == nil {
		t.Fatal("File on a missing path: want error")
	}
}
