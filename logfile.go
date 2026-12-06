package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/babarot/gh-mini/internal/instance"
)

// logPath is the file a gh-mini serving on the port in the background
// writes what it would tell a terminal to: $XDG_STATE_HOME/gh-mini/logs,
// next to the servers' files.
func logPath(port int) (string, error) {
	states, err := instance.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(states), "logs", strconv.Itoa(port)+".log"), nil
}

// logFile is the log of a gh-mini serving in the background. It begins
// anew each time a gh-mini starts on the port, so that it does not grow
// for good, and each line in it begins with the time it was written.
type logFile struct {
	path string
	f    *os.File

	mu sync.Mutex
	// mid tells that the last write ended within a line
	mid bool
	// gone tells that the gh-mini that started this one has returned,
	// and no longer reads what is written to it
	gone bool
}

func openLog(port int) (*logFile, error) {
	path, err := logPath(port)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	return &logFile{path: path, f: f}, nil
}

// writer writes to the log, and to w until detach: w is what the gh-mini
// that started this one relays to the terminal.
func (l *logFile) writer(w io.Writer) io.Writer {
	return logWriter{l, w}
}

// detach stops the writers writing to their w, once the gh-mini that
// started this one has returned: a pipe no one reads fills, and a write
// to it would wait for good.
func (l *logFile) detach() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.gone = true
}

func (l *logFile) Close() error { return l.f.Close() }

type logWriter struct {
	l *logFile
	w io.Writer
}

func (lw logWriter) Write(p []byte) (int, error) {
	l := lw.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.gone {
		_, _ = lw.w.Write(p)
	}
	// What cannot be written to the log is lost, and nothing else could
	// tell of it
	var b bytes.Buffer
	stamp := time.Now().Format("2006-01-02 15:04:05 ")
	for rest := p; len(rest) > 0; {
		if !l.mid {
			b.WriteString(stamp)
		}
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line = rest[:i+1]
		}
		b.Write(line)
		rest = rest[len(line):]
		l.mid = line[len(line)-1] != '\n'
	}
	_, _ = l.f.Write(b.Bytes())
	return len(p), nil
}
