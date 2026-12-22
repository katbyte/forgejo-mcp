package tools

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/katbyte/pandorest/client"
)

// avatarMost is the largest picture Forgejo takes for an avatar unless its administrator says otherwise ([picture] AVATAR_MAX_FILE_SIZE).
const avatarMost = 1 << 20

// pictureKinds is what Forgejo can read a picture as, by what the file holds rather than its name.
var pictureKinds = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// readLocalFile is a picture on the machine this server runs on, given by its full path, read whole when it is no larger than most.
func readLocalFile(file string, most int64) ([]byte, error) {
	file = strings.TrimSpace(file)
	if !filepath.IsAbs(file) {
		return nil, fmt.Errorf("from is %q: a picture is given by its full path from the top, on the machine this server runs on", file)
	}
	info, err := os.Stat(file)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s could not be read: %w", file, err)
	case info.IsDir():
		return nil, fmt.Errorf("%s is a folder, and a picture is one file", file)
	case info.Size() > most:
		return nil, fmt.Errorf("%s is %d bytes, and Forgejo takes a picture of %d at most unless its administrator allows more", file, info.Size(), most)
	default:
	}

	content, err := os.ReadFile(file) //nolint:gosec // G304: the path is a picture the operator asked to be sent
	if err != nil {
		return nil, fmt.Errorf("%s could not be read: %w", file, err)
	}
	if kind := http.DetectContentType(content); !pictureKinds[kind] {
		return nil, fmt.Errorf("%s is no PNG, JPEG, GIF or WebP picture, by what it holds (%s): Forgejo takes no other", file, kind)
	}

	return content, nil
}

// canSaveTo checks where a download is to go before it is fetched: a full path, and not a file that is there already.
func canSaveTo(to string) error {
	to = strings.TrimSpace(to)
	if !filepath.IsAbs(to) {
		return fmt.Errorf("to is %q: where to write it is a full path from the top, on the machine this server runs on", to)
	}
	if info, err := os.Stat(to); err == nil && !info.IsDir() {
		return fmt.Errorf("%s is there already, and is not written over: give another path, or move it away first", to)
	}

	return nil
}

// saveTo is where a download is written: a full path on the machine this server runs on, or a folder there that is, to hold it under the name
// Forgejo gives it. A file already there is never written over.
func saveTo(to, name string) (string, error) {
	if err := canSaveTo(to); err != nil {
		return "", err
	}
	to = strings.TrimSpace(to)
	if info, err := os.Stat(to); err == nil && info.IsDir() {
		if name = filepath.Base(strings.TrimSpace(name)); name == "" || name == "." || name == "/" {
			return "", fmt.Errorf("%s is a folder, and Forgejo gave no name to write it under there: give the whole path", to)
		}
		to = filepath.Join(to, name)
	}
	if _, err := os.Stat(to); err == nil {
		return "", fmt.Errorf("%s is there already, and is not written over: give another path, or move it away first", to)
	}

	return to, nil
}

// savedHere writes what a download holds to a new file, and takes the file away again when it could not be written whole.
func savedHere(to string, from io.Reader) (int64, error) {
	file, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the path is where the operator asked for it to be written
	if err != nil {
		return 0, fmt.Errorf("it could not be written to %s: %w", to, err)
	}
	size, err := io.Copy(file, from)
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err != nil {
		// a part passes for the whole: it is this call's own file, made a moment ago, and is taken away again
		_ = os.Remove(to)

		return 0, fmt.Errorf("it was not all fetched, and the part written to %s was removed: %w", to, err)
	}

	return size, nil
}

// readFrom is the whole of a file on the machine this server runs on, given by its full path, as a tool's from names one to send.
func readFrom(file string) ([]byte, error) {
	file = strings.TrimSpace(file)
	if !filepath.IsAbs(file) {
		return nil, fmt.Errorf("from is %q: a file is given by its full path from the top, on the machine this server runs on", file)
	}
	if info, err := os.Stat(file); err == nil && info.IsDir() {
		return nil, fmt.Errorf("%s is a folder, and a file is sent one at a time", file)
	}

	raw, err := os.ReadFile(file) //nolint:gosec // G304: the path is a file the operator asked to be sent
	if err != nil {
		return nil, fmt.Errorf("%s could not be read: %w", file, err)
	}

	return raw, nil
}

// upload is a file on the machine this server runs on, opened to be sent: it is read as it is sent rather than all at once. Close it once the call
// is done.
type upload struct {
	client.File

	size int64
	file *os.File
}

// Close lets the file go, sent or not.
func (u upload) Close() error { return u.file.Close() }

// openUpload is a file on the machine this server runs on, given by its full path, ready to send as an upload under its own name.
func openUpload(file string) (upload, error) {
	file = strings.TrimSpace(file)
	if !filepath.IsAbs(file) {
		return upload{}, fmt.Errorf("from is %q: a file is given by its full path from the top, on the machine this server runs on", file)
	}
	info, err := os.Stat(file)
	switch {
	case err != nil:
		return upload{}, fmt.Errorf("%s could not be read: %w", file, err)
	case info.IsDir():
		return upload{}, fmt.Errorf("%s is a folder, and one file is sent", file)
	}
	opened, err := os.Open(file) //nolint:gosec // G304: the path is a file the operator asked to be sent
	if err != nil {
		return upload{}, fmt.Errorf("%s could not be read: %w", file, err)
	}

	return upload{Name: filepath.Base(file), Content: opened, size: info.Size(), file: opened}, nil
}
