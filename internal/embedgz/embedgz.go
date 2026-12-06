package embedgz

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

// MustGunzip decompresses gzip-encoded bytes produced at build time.
func MustGunzip(data []byte) []byte {
	out, err := Gunzip(data)
	if err != nil {
		panic("embedgz: failed to decompress embedded payload: " + err.Error())
	}
	return out
}

// Gunzip decompresses gzip-encoded bytes.
func Gunzip(data []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MustSub returns fs.Sub(fsys, dir) and panics on error.
func MustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic("embedgz: fs.Sub(" + dir + ") failed: " + err.Error())
	}
	return sub
}

// FS wraps an fs.FS whose files may be stored with a ".gz" suffix and serves
// them transparently under their uncompressed names, caching decompressed
// contents in memory.
type FS struct {
	base  fs.FS
	mu    sync.RWMutex
	cache map[string][]byte
}

var (
	_ fs.FS         = (*FS)(nil)
	_ fs.ReadFileFS = (*FS)(nil)
	_ fs.ReadDirFS  = (*FS)(nil)
	_ fs.StatFS     = (*FS)(nil)
)

// NewFS creates a transparent gzip-decompressing FS over base.
func NewFS(base fs.FS) *FS {
	return &FS{
		base:  base,
		cache: make(map[string][]byte),
	}
}

func (f *FS) loadCompressed(gzPath string) ([]byte, error) {
	f.mu.RLock()
	if data, ok := f.cache[gzPath]; ok {
		f.mu.RUnlock()
		return data, nil
	}
	f.mu.RUnlock()

	raw, err := fs.ReadFile(f.base, gzPath)
	if err != nil {
		return nil, err
	}
	plain, err := Gunzip(raw)
	if err != nil {
		return nil, fmt.Errorf("gunzip %s: %w", gzPath, err)
	}

	f.mu.Lock()
	f.cache[gzPath] = plain
	f.mu.Unlock()
	return plain, nil
}

func (f *FS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if file, err := f.base.Open(name); err == nil {
		info, statErr := file.Stat()
		if statErr != nil {
			_ = file.Close()
			return nil, statErr
		}
		if info.IsDir() {
			_ = file.Close()
			entries, err := f.ReadDir(name)
			if err != nil {
				return nil, err
			}
			return &memDir{
				name:    baseName(name),
				entries: entries,
			}, nil
		}
		return file, nil
	}

	gzPath := name + ".gz"
	plain, err := f.loadCompressed(gzPath)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return &memFile{
		name:   baseName(name),
		reader: bytes.NewReader(plain),
		size:   int64(len(plain)),
	}, nil
}

func (f *FS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrInvalid}
	}
	if data, err := fs.ReadFile(f.base, name); err == nil {
		return data, nil
	}
	plain, err := f.loadCompressed(name + ".gz")
	if err != nil {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	out := make([]byte, len(plain))
	copy(out, plain)
	return out, nil
}

func (f *FS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if info, err := fs.Stat(f.base, name); err == nil {
		return info, nil
	}
	plain, err := f.loadCompressed(name + ".gz")
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	return memFileInfo{
		name: baseName(name),
		size: int64(len(plain)),
		mode: 0o444,
	}, nil
}

func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	rawEntries, err := fs.ReadDir(f.base, name)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(rawEntries))
	entries := make([]fs.DirEntry, 0, len(rawEntries))
	for _, entry := range rawEntries {
		entryName := entry.Name()
		isGZ := !entry.IsDir() && strings.HasSuffix(entryName, ".gz")
		exposed := entryName
		if isGZ {
			exposed = strings.TrimSuffix(entryName, ".gz")
		}
		if _, dup := seen[exposed]; dup {
			continue
		}
		seen[exposed] = struct{}{}
		if !isGZ {
			entries = append(entries, entry)
			continue
		}
		fullGZ := entryName
		if name != "." {
			fullGZ = name + "/" + entryName
		}
		entries = append(entries, &gzDirEntry{
			fsys:   f,
			name:   exposed,
			gzPath: fullGZ,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	return entries, nil
}

func baseName(name string) string {
	if name == "." {
		return "."
	}
	return path.Base(name)
}

type memFile struct {
	name   string
	reader *bytes.Reader
	size   int64
}

var (
	_ fs.File       = (*memFile)(nil)
	_ io.ReadSeeker = (*memFile)(nil)
	_ io.ReaderAt   = (*memFile)(nil)
)

func (m *memFile) Stat() (fs.FileInfo, error) {
	return memFileInfo{name: m.name, size: m.size, mode: 0o444}, nil
}

func (m *memFile) Read(p []byte) (int, error) {
	return m.reader.Read(p)
}

func (m *memFile) Seek(offset int64, whence int) (int64, error) {
	return m.reader.Seek(offset, whence)
}

func (m *memFile) ReadAt(p []byte, off int64) (int, error) {
	return m.reader.ReadAt(p, off)
}

func (m *memFile) Close() error {
	return nil
}

type memDir struct {
	name    string
	entries []fs.DirEntry
	offset  int
}

var _ fs.ReadDirFile = (*memDir)(nil)

func (d *memDir) Stat() (fs.FileInfo, error) {
	return memFileInfo{name: d.name, mode: fs.ModeDir | 0o555}, nil
}

func (d *memDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.name, Err: fs.ErrInvalid}
}

func (d *memDir) Close() error {
	return nil
}

func (d *memDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		out := d.entries[d.offset:]
		d.offset = len(d.entries)
		return out, nil
	}
	if d.offset >= len(d.entries) {
		return nil, io.EOF
	}
	end := d.offset + n
	if end > len(d.entries) {
		end = len(d.entries)
	}
	out := d.entries[d.offset:end]
	d.offset = end
	return out, nil
}

type gzDirEntry struct {
	fsys   *FS
	name   string
	gzPath string
}

func (e *gzDirEntry) Name() string               { return e.name }
func (e *gzDirEntry) IsDir() bool                { return false }
func (e *gzDirEntry) Type() fs.FileMode          { return 0 }
func (e *gzDirEntry) Info() (fs.FileInfo, error) {
	plain, err := e.fsys.loadCompressed(e.gzPath)
	if err != nil {
		return nil, err
	}
	return memFileInfo{name: e.name, size: int64(len(plain)), mode: 0o444}, nil
}

type memFileInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (i memFileInfo) Name() string       { return i.name }
func (i memFileInfo) Size() int64        { return i.size }
func (i memFileInfo) Mode() fs.FileMode  { return i.mode }
func (i memFileInfo) ModTime() time.Time { return time.Time{} }
func (i memFileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i memFileInfo) Sys() any           { return nil }
