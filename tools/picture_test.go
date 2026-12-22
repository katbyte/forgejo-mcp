package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// pngHeader is the start of a PNG file, which is all Forgejo's own check of a picture and this server's read: enough to be told a PNG by what it holds.
var pngHeader = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

// picture is a PNG on disk for a test, by its full path.
func picture(t *testing.T) string {
	t.Helper()

	file := filepath.Join(t.TempDir(), "logo.png")
	if err := os.WriteFile(file, pngHeader, 0o600); err != nil {
		t.Fatal(err)
	}

	return file
}

// notPicture is a file on disk that holds text, by its full path.
func notPicture(t *testing.T) string {
	t.Helper()

	file := filepath.Join(t.TempDir(), "logo.png")
	if err := os.WriteFile(file, []byte("just words"), 0o600); err != nil {
		t.Fatal(err)
	}

	return file
}
