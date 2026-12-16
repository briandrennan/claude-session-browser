package bundle

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Limits bound what an upload may unpack to.
type Limits struct {
	MaxBytes int64 // total unpacked bytes of kept files
	MaxFiles int   // kept files
}

// Result describes an unpacked upload.
type Result struct {
	Format  string `json:"format"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
	Skipped int    `json:"skipped"` // entries that are not transcripts, or not regular files
}

// ErrLimit is returned when an archive unpacks past its Limits.
var ErrLimit = errors.New("upload unpacks past the size limit")

// Extract unpacks the archive (zip, tar, tar.gz) or bare transcript (.jsonl) in f into
// dest, keeping only transcript files. Entries are never written outside dest: absolute
// paths and paths with ".." are rejected, and links, devices and other non-regular files
// are skipped. name is the upload's file name, used for a bare transcript.
func Extract(f *os.File, name, dest string, lim Limits) (Result, error) {
	var res Result
	head := make([]byte, 512)
	n, _ := f.ReadAt(head, 0)
	head = head[:n]
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return res, err
	}
	x := &extractor{dest: dest, lim: lim, res: &res}
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")) || bytes.HasPrefix(head, []byte("PK\x05\x06")):
		res.Format = "zip"
		fi, err := f.Stat()
		if err != nil {
			return res, err
		}
		zr, err := zip.NewReader(f, fi.Size())
		if err != nil {
			return res, fmt.Errorf("read zip: %w", err)
		}
		for _, zf := range zr.File {
			if err := x.zipEntry(zf); err != nil {
				return res, err
			}
		}
	case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		res.Format = "tgz"
		gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
		if err != nil {
			return res, fmt.Errorf("read gzip: %w", err)
		}
		defer gz.Close()
		if err := x.tarStream(gz); err != nil {
			return res, err
		}
	case isTar(head):
		res.Format = "tar"
		if err := x.tarStream(bufio.NewReaderSize(f, 1<<20)); err != nil {
			return res, err
		}
	case bytes.HasPrefix(bytes.TrimLeft(head, " \t\r\n\xef\xbb\xbf"), []byte("{")):
		res.Format = "jsonl"
		base := path.Base(strings.ReplaceAll(name, `\`, "/"))
		if !strings.HasSuffix(base, ".jsonl") {
			base = strings.TrimSuffix(base, path.Ext(base)) + ".jsonl"
		}
		if err := x.write(base, f, -1); err != nil {
			return res, err
		}
	default:
		return res, errors.New("not a zip, tar, tar.gz or .jsonl file")
	}
	if res.Files == 0 {
		return res, errors.New("no Claude Code transcripts (.jsonl) found in the upload")
	}
	return res, nil
}

func isTar(head []byte) bool {
	return len(head) >= 262 && string(head[257:262]) == "ustar"
}

type extractor struct {
	dest string
	lim  Limits
	res  *Result
}

func (x *extractor) zipEntry(zf *zip.File) error {
	if zf.FileInfo().IsDir() {
		return nil
	}
	if !zf.Mode().IsRegular() || !keep(zf.Name) { // symlinks and the like, or not read by the browser
		x.res.Skipped++
		return nil
	}
	rc, err := zf.Open()
	if err != nil {
		return fmt.Errorf("%s: %w", zf.Name, err)
	}
	defer rc.Close()
	return x.write(zf.Name, rc, int64(zf.UncompressedSize64))
}

func (x *extractor) tarStream(r io.Reader) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		switch h.Typeflag {
		case tar.TypeDir, tar.TypeXGlobalHeader: // implied by file paths; neither counts as skipped
		case tar.TypeReg, tar.TypeRegA:
			if !keep(h.Name) {
				x.res.Skipped++
			} else if err := x.write(h.Name, tr, h.Size); err != nil {
				return err
			}
		default: // links, devices, fifos
			x.res.Skipped++
		}
	}
}

// keep reports whether an archive entry is a file the browser reads.
func keep(name string) bool {
	name = strings.ReplaceAll(name, `\`, "/")
	base := path.Base(name)
	if strings.HasPrefix(base, "._") || strings.Contains("/"+name, "/__MACOSX/") {
		return false // macOS resource forks
	}
	return strings.HasSuffix(base, ".jsonl") || strings.HasSuffix(base, ".meta.json") ||
		base == "sessions-index.json" || base == ManifestName
}

// safeRel turns an archive entry name into a path relative to dest, or fails.
func safeRel(name string) (string, error) {
	n := strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(n, "/") || len(n) > 1 && n[1] == ':' {
		return "", fmt.Errorf("unsafe path %q in upload (absolute)", name)
	}
	for _, part := range strings.Split(n, "/") {
		if part == ".." {
			return "", fmt.Errorf("unsafe path %q in upload (..)", name)
		}
	}
	rel := filepath.FromSlash(path.Clean(n))
	if !filepath.IsLocal(rel) || strings.ContainsRune(n, 0) {
		return "", fmt.Errorf("unsafe path %q in upload", name)
	}
	return rel, nil
}

func (x *extractor) write(name string, r io.Reader, size int64) error {
	rel, err := safeRel(name)
	if err != nil {
		return err
	}
	if x.lim.MaxFiles > 0 && x.res.Files >= x.lim.MaxFiles {
		return fmt.Errorf("upload has more than %d transcript files", x.lim.MaxFiles)
	}
	left := x.lim.MaxBytes - x.res.Bytes
	if x.lim.MaxBytes > 0 && size > left {
		return ErrLimit
	}
	dst := filepath.Join(x.dest, rel)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	// O_EXCL: a duplicate entry must not overwrite (or follow) what is already there.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		x.res.Skipped++
		return nil
	}
	if err != nil {
		return err
	}
	src := r
	if x.lim.MaxBytes > 0 {
		src = io.LimitReader(r, left+1) // the archive's declared size is not trusted
	}
	n, err := io.Copy(out, src)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	x.res.Bytes += n
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if x.lim.MaxBytes > 0 && x.res.Bytes > x.lim.MaxBytes {
		return ErrLimit
	}
	x.res.Files++
	return nil
}
