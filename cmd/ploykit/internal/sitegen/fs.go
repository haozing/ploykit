package sitegen

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
)

// MemFS is a small read-only in-memory fs.FS used for embedded history
// snapshots and test fixtures. It implements ReadFileFS, ReadDirFS and StatFS
// so fs.WalkDir / fs.Sub work on it.
type MemFS struct {
	files map[string][]byte
	dirs  map[string][]fs.DirEntry
}

// NewMemFS builds an in-memory filesystem from slash-separated relative paths.
func NewMemFS(files map[string][]byte) *MemFS {
	m := &MemFS{files: map[string][]byte{}, dirs: map[string][]fs.DirEntry{}}
	dirSet := map[string]bool{".": true}
	cleaned := make(map[string][]byte, len(files))
	names := make([]string, 0, len(files))
	for name, data := range files {
		clean := path.Clean(strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./"))
		if clean == "." || clean == "" || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
			continue
		}
		cleaned[clean] = data
		names = append(names, clean)
	}
	sort.Strings(names)
	for _, name := range names {
		data := cleaned[name]
		m.files[name] = append([]byte(nil), data...)
		dir := path.Dir(name)
		for dir != "." && dir != "/" && dir != "" {
			dirSet[dir] = true
			dir = path.Dir(dir)
		}
	}
	for dir := range dirSet {
		entries := make([]fs.DirEntry, 0)
		for file := range m.files {
			if path.Dir(file) == dir {
				entries = append(entries, memDirEntry{info: memFileInfo{name: path.Base(file), size: int64(len(m.files[file]))}})
			}
		}
		for sub := range dirSet {
			if sub != "." && path.Dir(sub) == dir {
				entries = append(entries, memDirEntry{info: memFileInfo{name: path.Base(sub), dir: true}})
			}
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		m.dirs[dir] = entries
	}
	return m
}

func cleanMemName(name string) string {
	return path.Clean(strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./"))
}

func (m *MemFS) Open(name string) (fs.File, error) {
	clean := cleanMemName(name)
	if data, ok := m.files[clean]; ok {
		return &memFile{info: memFileInfo{name: path.Base(clean), size: int64(len(data))}, data: data}, nil
	}
	if entries, ok := m.dirs[clean]; ok {
		return &memDir{info: memFileInfo{name: path.Base(clean), dir: true}, entries: append([]fs.DirEntry(nil), entries...)}, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func (m *MemFS) ReadFile(name string) ([]byte, error) {
	clean := cleanMemName(name)
	data, ok := m.files[clean]
	if !ok {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	return append([]byte(nil), data...), nil
}

func (m *MemFS) ReadDir(name string) ([]fs.DirEntry, error) {
	clean := cleanMemName(name)
	entries, ok := m.dirs[clean]
	if !ok {
		if _, isFile := m.files[clean]; isFile {
			return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
		}
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	out := make([]fs.DirEntry, len(entries))
	copy(out, entries)
	return out, nil
}

func (m *MemFS) Stat(name string) (fs.FileInfo, error) {
	clean := cleanMemName(name)
	if data, ok := m.files[clean]; ok {
		return memFileInfo{name: path.Base(clean), size: int64(len(data))}, nil
	}
	if _, ok := m.dirs[clean]; ok {
		return memFileInfo{name: path.Base(clean), dir: true}, nil
	}
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
}

type memFileInfo struct {
	name string
	size int64
	dir  bool
}

func (i memFileInfo) Name() string { return i.name }
func (i memFileInfo) Size() int64  { return i.size }
func (i memFileInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}
func (i memFileInfo) ModTime() time.Time { return time.Time{} }
func (i memFileInfo) IsDir() bool        { return i.dir }
func (i memFileInfo) Sys() any           { return nil }

type memDirEntry struct {
	info memFileInfo
}

func (e memDirEntry) Name() string               { return e.info.name }
func (e memDirEntry) IsDir() bool                { return e.info.IsDir() }
func (e memDirEntry) Type() fs.FileMode          { return e.info.Mode().Type() }
func (e memDirEntry) Info() (fs.FileInfo, error) { return e.info, nil }

type memFile struct {
	info memFileInfo
	data []byte
	off  int
}

func (f *memFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *memFile) Read(p []byte) (int, error) {
	if f.off >= len(f.data) {
		return 0, io.EOF
	}
	n := copy(p, f.data[f.off:])
	f.off += n
	return n, nil
}
func (f *memFile) Close() error { return nil }

type memDir struct {
	info    memFileInfo
	entries []fs.DirEntry
}

func (d *memDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *memDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.name, Err: fs.ErrInvalid}
}
func (d *memDir) Close() error { return nil }
func (d *memDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 || n >= len(d.entries) {
		out := append([]fs.DirEntry(nil), d.entries...)
		d.entries = nil
		return out, nil
	}
	out := append([]fs.DirEntry(nil), d.entries[:n]...)
	d.entries = d.entries[n:]
	return out, nil
}

// ExtractTarGz extracts a gzipped tar archive (as produced by
// tools/snapshot-template.sh) into an in-memory filesystem.
func ExtractTarGz(payload []byte) (fs.FS, error) {
	gz, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("extract history archive: gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("extract history archive: %w", err)
		}
		name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if name == "." || name == "" {
			continue
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		if strings.HasPrefix(name, "../") || path.IsAbs(name) {
			return nil, fmt.Errorf("extract history archive: unsafe path %q", hdr.Name)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("extract history archive: read %s: %w", name, err)
		}
		files[name] = data
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("extract history archive: archive is empty")
	}
	return NewMemFS(files), nil
}
