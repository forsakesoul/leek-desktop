// Package logs keeps what the app has to say in a file on this machine, for
// whoever runs it to hand over. Nothing is sent anywhere. What names an
// instrument or a user is taken out before it is written.
package logs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	name    = "app.log"
	oldName = "app.log.1"
	crash   = "crash.log" // mygo writes it, in the logs directory
)

var maxSize = 1 << 20 // smaller in tests

var (
	// The query of an address, which is where codes and searches go.
	query = regexp.MustCompile(`(https?://[^\s"'?#]*)[?#][^\s"']*`)
	// Sina's quote addresses carry theirs without a question mark.
	list = regexp.MustCompile(`\blist=[^\s"']*`)
	// The codes as the app, Sina and Tencent write them, and bare ones.
	codes = regexp.MustCompile(`(?i:(sh|sz|bj)\d{6}|hk\d{5}|(usr_|gb_)[a-z0-9.$_]+|(nf_|hf_)[a-z0-9]+|fu?_\d{6}|cc_[a-z]+|btc_btc[a-z]+)|hk[A-Z]{2,}|\bus[A-Z][A-Z0-9.]*|\b\d{6}\b`)
	// Anyone's home, as a stack trace or another machine's error has it.
	homes = regexp.MustCompile(`(?i)(/Users/|/home/|[a-z]:[\\/]+Users[\\/]+)[^\\/\s"':]+`)
)

// Redact takes out of s the queries of addresses, the codes of instruments
// and the home directory.
func Redact(s string) string {
	// The one known goes first: a name with a space in it is cut short by
	// the pattern.
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		for _, h := range []string{home, strings.ReplaceAll(home, `\`, `\\`), filepath.ToSlash(home)} {
			s = strings.ReplaceAll(s, h, "~")
		}
	}
	s = homes.ReplaceAllString(s, "~")
	s = query.ReplaceAllString(s, "$1?…")
	s = list.ReplaceAllString(s, "list=…")
	return codes.ReplaceAllString(s, "<code>")
}

// Writer appends to app.log in a directory, redacted, each write on a line
// that starts with the time. Past a megabyte the file becomes app.log.1 and a
// new one is begun.
type Writer struct {
	dir string
	mu  sync.Mutex
}

func New(dir string) *Writer { return &Writer{dir: dir} }

// Write never fails: a log that cannot be written is not the app's trouble,
// and an error would stop an io.MultiWriter from reaching the rest.
func (w *Writer) Write(p []byte) (int, error) {
	line := time.Now().Format("2006-01-02 15:04:05 ") + strings.TrimRight(Redact(string(p)), "\n")
	line = line[:min(len(line), maxSize-1)] + "\n"
	w.mu.Lock()
	defer w.mu.Unlock()
	path := filepath.Join(w.dir, name)
	if os.MkdirAll(w.dir, 0o700) != nil {
		return len(p), nil
	}
	if fi, err := os.Stat(path); err == nil && fi.Size()+int64(len(line)) > int64(maxSize) {
		_ = os.Rename(path, filepath.Join(w.dir, oldName))
	}
	if f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
		_, _ = f.WriteString(line)
		_ = f.Close()
	}
	return len(p), nil
}

// Export puts the logs of dir, the app's and the crashes', into one text at
// path, under the version and the system, and redacted once more: the crash
// log was written by the runtime as it was.
func Export(path, dir, version string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "version: %s\nsystem: %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
	for _, n := range []string{oldName, name, crash} {
		fmt.Fprintf(&b, "\n==== %s ====\n", n)
		switch text, err := os.ReadFile(filepath.Join(dir, n)); {
		case errors.Is(err, fs.ErrNotExist):
			b.WriteString("(none)\n")
		case err != nil:
			fmt.Fprintf(&b, "(unreadable: %v)\n", err)
		default:
			b.Write(text)
		}
	}
	return os.WriteFile(path, []byte(Redact(b.String())), 0o600)
}
