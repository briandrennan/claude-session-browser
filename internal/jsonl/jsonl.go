// Package jsonl reads JSON Lines files such as Claude Code transcripts.
package jsonl

import (
	"bufio"
	"errors"
	"io"
	"os"
)

// Stop, returned by a Lines callback, ends the read early with a nil error.
var Stop = errors.New("stop")

// Lines calls fn for every line of r with its terminator (a blank line is "\n"), including a
// final unterminated one; a partial line is delivered before a read error is returned. Lines have no length limit. It returns the first error of fn or the reader.
func Lines(r io.Reader, fn func(line []byte) error) error {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if ferr := fn(line); ferr == Stop {
				return nil
			} else if ferr != nil {
				return ferr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// File is Lines over the file at path.
func File(path string, fn func(line []byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return Lines(f, fn)
}
