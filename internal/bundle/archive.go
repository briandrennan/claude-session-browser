// Package bundle writes session archives (zip, tar, tar.gz) and safely unpacks uploaded ones.
package bundle

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Formats are the archive formats Writer supports, by the name the API uses.
var Formats = map[string]struct{ Ext, ContentType string }{
	"zip": {".zip", "application/zip"},
	"tar": {".tar", "application/x-tar"},
	"tgz": {".tar.gz", "application/gzip"},
}

// NormalizeFormat maps accepted spellings to a key of Formats.
func NormalizeFormat(f string) (string, error) {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f), ".")) {
	case "", "zip":
		return "zip", nil
	case "tar":
		return "tar", nil
	case "tgz", "tar.gz", "gz", "gzip", "targz":
		return "tgz", nil
	}
	return "", fmt.Errorf("format must be zip, tar or tgz, not %q", f)
}

// Writer adds files to an archive. Tar needs each file's size before its content, so
// content produced on the fly (redaction) is spooled to a temporary file in tmpDir first.
type Writer struct {
	format string
	tmpDir string
	zw     *zip.Writer
	tw     *tar.Writer
	gz     *gzip.Writer
	dirs   map[string]bool
}

func NewWriter(w io.Writer, format, tmpDir string) (*Writer, error) {
	format, err := NormalizeFormat(format)
	if err != nil {
		return nil, err
	}
	a := &Writer{format: format, tmpDir: tmpDir, dirs: map[string]bool{}}
	switch format {
	case "zip":
		a.zw = zip.NewWriter(w)
	case "tar":
		a.tw = tar.NewWriter(w)
	case "tgz":
		a.gz = gzip.NewWriter(w)
		a.tw = tar.NewWriter(a.gz)
	}
	return a, nil
}

// AddBytes adds a small in-memory file.
func (a *Writer) AddBytes(name string, b []byte, mod time.Time) error {
	return a.add(name, int64(len(b)), mod, bytes.NewReader(b))
}

// AddFile adds the file at path under name. A non-nil transform rewrites its content.
func (a *Writer) AddFile(name, path string, transform func(io.Reader, io.Writer) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if transform == nil {
		return a.add(name, fi.Size(), fi.ModTime(), f)
	}
	if a.zw != nil { // zip needs no size up front
		fw, err := a.zipHeader(name, fi.ModTime())
		if err != nil {
			return err
		}
		return transform(f, fw)
	}
	tmp, err := os.CreateTemp(a.tmpDir, "spool-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := transform(f, tmp); err != nil {
		return err
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return a.add(name, size, fi.ModTime(), tmp)
}

func (a *Writer) zipHeader(name string, mod time.Time) (io.Writer, error) {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: mod}
	h.SetMode(0o644)
	return a.zw.CreateHeader(h)
}

func (a *Writer) add(name string, size int64, mod time.Time, r io.Reader) error {
	if a.zw != nil {
		fw, err := a.zipHeader(name, mod)
		if err != nil {
			return err
		}
		_, err = io.Copy(fw, r)
		return err
	}
	if err := a.tarDirs(name, mod); err != nil {
		return err
	}
	if err := a.tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: size, ModTime: mod, Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
		return err
	}
	n, err := io.Copy(a.tw, io.LimitReader(r, size))
	if err == nil && n != size {
		err = fmt.Errorf("%s: wrote %d of %d bytes (file changed while archiving)", name, n, size)
	}
	return err
}

// tarDirs writes entries for the parent directories of name, so tools that extract
// without creating parents still work.
func (a *Writer) tarDirs(name string, mod time.Time) error {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		d := strings.Join(parts[:i], "/") + "/"
		if a.dirs[d] {
			continue
		}
		a.dirs[d] = true
		if err := a.tw.WriteHeader(&tar.Header{Name: d, Mode: 0o755, ModTime: mod, Typeflag: tar.TypeDir, Format: tar.FormatPAX}); err != nil {
			return err
		}
	}
	return nil
}

func (a *Writer) Close() error {
	if a.zw != nil {
		return a.zw.Close()
	}
	if err := a.tw.Close(); err != nil {
		return err
	}
	if a.gz != nil {
		return a.gz.Close()
	}
	return nil
}
