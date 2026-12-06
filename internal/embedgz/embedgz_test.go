package embedgz

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"testing"
	"testing/fstest"
)

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMustGunzipRoundTrip(t *testing.T) {
	want := []byte("GBFR PE Patch Tool — 游戏内昵称测试 1234567890")
	gz := gzipBytes(t, want)
	got := MustGunzip(gz)
	if !bytes.Equal(got, want) {
		t.Fatalf("round-trip mismatch: got %q, want %q", got, want)
	}
}

func TestFSPassesFSTestAndSupportsSubAndSeek(t *testing.T) {
	html := []byte("<!doctype html><html><body>Hello GBFR</body></html>")
	js := []byte("console.log('中文测试');")
	woff2 := []byte{0x77, 0x4F, 0x46, 0x32, 0x00, 0x01, 0x02, 0x03} // raw uncompressed asset

	backing := fstest.MapFS{
		"frontend/dist/index.html.gz":           {Data: gzipBytes(t, html)},
		"frontend/dist/assets/index.js.gz":      {Data: gzipBytes(t, js)},
		"frontend/dist/assets/font.woff2":       {Data: woff2},
		"data/sigils.json.gz":                   {Data: gzipBytes(t, []byte(`{"ok":true}`))},
	}

	gzFS := NewFS(backing)
	if err := fstest.TestFS(gzFS,
		"frontend/dist/index.html",
		"frontend/dist/assets/index.js",
		"frontend/dist/assets/font.woff2",
		"data/sigils.json",
	); err != nil {
		t.Fatalf("fstest.TestFS failed: %v", err)
	}

	// Verify Wails-style fs.Sub + Stat uncompressed Size + io.ReadSeeker.
	sub := MustSub(gzFS, "frontend/dist")
	f, err := sub.Open("index.html")
	if err != nil {
		t.Fatalf("sub.Open(index.html) failed: %v", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		t.Fatalf("Stat failed: %v", err)
	}
	if info.Size() != int64(len(html)) || info.Name() != "index.html" {
		t.Fatalf("unexpected Stat: name=%q size=%d want=%d", info.Name(), info.Size(), len(html))
	}

	seeker, ok := f.(io.ReadSeeker)
	if !ok {
		t.Fatalf("opened gzipped file must implement io.ReadSeeker")
	}
	if _, err := seeker.Seek(10, io.SeekStart); err != nil {
		t.Fatalf("Seek failed: %v", err)
	}
	rest, err := io.ReadAll(seeker)
	if err != nil {
		t.Fatalf("ReadAll after Seek failed: %v", err)
	}
	if !bytes.Equal(rest, html[10:]) {
		t.Fatalf("seek read mismatch: got %q, want %q", rest, html[10:])
	}

	// Verify raw passthrough asset (e.g. .woff2) reads identically.
	gotFont, err := fs.ReadFile(sub, "assets/font.woff2")
	if err != nil || !bytes.Equal(gotFont, woff2) {
		t.Fatalf("raw font mismatch: err=%v got=%x", err, gotFont)
	}
}
