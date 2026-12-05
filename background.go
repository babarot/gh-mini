package main

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// backgroundEnv marks a gh-mini started by --background. Its value is a
// token the gh-mini writes to its stdout and stderr once it serves, for
// the one that started it to stop relaying them and return.
const backgroundEnv = "GH_MINI_BACKGROUND"

// exitCode is a status to exit with, what is wrong told already.
type exitCode int

func (c exitCode) Error() string { return fmt.Sprintf("exit status %d", int(c)) }

// executable is the gh-mini --background starts again, out of the way
// of a test.
var executable = os.Executable

// background starts gh-mini again with args, out of the terminal's
// session, and relays what it writes until it serves. It returns then,
// and the gh-mini keeps serving until --shutdown stops it. A gh-mini that
// fails to start exits with its status, and one that ends well, having
// opened another gh-mini, returns as it does.
func background(args []string, stdout, stderr io.Writer) error {
	exe, err := executable()
	if err != nil {
		return err
	}
	token := rand.Text()
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), backgroundEnv+"="+token)
	detach(cmd)
	// Pipes of their own, not cmd.StdoutPipe: Wait would close them
	outr, outw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer outr.Close()
	errr, errw, err := os.Pipe()
	if err != nil {
		outw.Close()
		return err
	}
	defer errr.Close()
	cmd.Stdout, cmd.Stderr = outw, errw
	err = cmd.Start()
	outw.Close()
	errw.Close()
	if err != nil {
		return err
	}
	out, errs := make(chan bool, 1), make(chan bool, 1)
	go func() { out <- relay(outr, stdout, token) }()
	go func() { errs <- relay(errr, stderr, token) }()
	if <-out && <-errs {
		return cmd.Process.Release()
	}
	// It ended before it served, and told why. One that ends well has
	// found a gh-mini serving the directory since, and opened it
	if err := cmd.Wait(); err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() > 0 {
			return exitCode(ee.ExitCode())
		}
		return err
	}
	return nil
}

// relay copies the lines of r to w until the line token, and tells
// whether it came.
func relay(r io.Reader, w io.Writer, token string) bool {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if sc.Text() == token {
			return true
		}
		fmt.Fprintln(w, sc.Text())
	}
	return false
}

// backgrounded tells whether this gh-mini was started by --background,
// and if it was, returns what tells the one that started it that it
// serves.
func backgrounded() (ready func(stdout, stderr io.Writer), ok bool) {
	token, ok := os.LookupEnv(backgroundEnv)
	if !ok {
		return nil, false
	}
	// Not for what it starts, git and the browser
	os.Unsetenv(backgroundEnv)
	// Once the one that started it returns, its stdout and stderr are
	// pipes no one reads, and a write to them must fail, not kill it
	signal.Ignore(syscall.SIGPIPE)
	return func(stdout, stderr io.Writer) {
		fmt.Fprintln(stdout, token)
		fmt.Fprintln(stderr, token)
	}, true
}
