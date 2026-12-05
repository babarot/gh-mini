package instance

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// DirOptions are what a gh-mini asks of a directory it opens, every value
// given: the defaults of its flags and the environment of the shell it
// was typed in are read by the command, not by the server.
type DirOptions struct {
	Skip         []string `json:"skip"`
	Translations string   `json:"translations"`
	NoChanges    bool     `json:"noChanges"`
	NoReload     bool     `json:"noReload"`
}

// OpenRequest asks a server to open a directory, or a file in one.
type OpenRequest struct {
	// Root is the directory, its symlinks resolved, and Path the URL path
	// in it to open, "/" for the directory itself. The server resolves
	// Root again rather than trust it.
	Root    string     `json:"root"`
	Path    string     `json:"path"`
	Options DirOptions `json:"options"`
	// Explicit tells that the command line gave options of the directory:
	// one served already is opened again with them.
	Explicit bool `json:"explicit"`
	// Background keeps the directory served until --shutdown names it.
	// Otherwise it is served while the request is open: the server
	// answers it, then holds it until the gh-mini that sent it ends.
	Background bool `json:"background"`
}

// OpenReply tells where a directory opened is.
type OpenReply struct {
	// Path is the URL path to open, under the server's URL: the path of
	// the directory and the one asked for in it, or for a file in a
	// directory served already, in that one.
	Path string `json:"path"`
	// Dir is the directory Path is in.
	Dir string `json:"dir"`
}

// Served is a directory a server serves.
type Served struct {
	Dir string `json:"dir"`
	// Repo is the GitHub repository of the origin remote, "owner/name",
	// or "" when there is none.
	Repo string `json:"repo,omitempty"`
	// Path is the URL path it is served at, under the server's URL.
	Path string `json:"path"`
	// Background tells that it is served until --shutdown names it.
	Background bool `json:"background"`
}

// Control is what a server does on the control requests.
type Control interface {
	// Open opens a directory as req asks. Unless req.Background, it is
	// served until release is called, or until done is closed, when
	// --shutdown takes the directory away.
	Open(req OpenRequest) (reply OpenReply, release func(), done <-chan struct{}, err error)
	// Close stops serving a directory, and tells whether it was served.
	Close(dir string) bool
	// Dirs are the directories served.
	Dirs() []Served
}

// closeRequest names the directory --shutdown takes away.
type closeRequest struct {
	Dir string `json:"dir"`
}

// Handler answers the control requests for the server, at Path: GET ping
// tells it is running, POST shutdown calls shutdown after answering, GET
// dirs lists the directories, POST open and POST close open one and take
// one away. Requests without the token are refused, and so are requests
// with fields the server does not know, rather than taken without them.
func (in *Instance) Handler(ctl Control, shutdown func()) http.Handler {
	var once sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(token), []byte(in.Token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		action := strings.TrimPrefix(r.URL.Path, Path)
		method := map[string]string{"ping": http.MethodGet, "dirs": http.MethodGet, "shutdown": http.MethodPost, "open": http.MethodPost, "close": http.MethodPost}[action]
		switch {
		case method == "":
			http.NotFound(w, r)
			return
		case r.Method != method:
			w.Header().Set("Allow", method)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch action {
		case "ping":
			w.WriteHeader(http.StatusNoContent)
		case "shutdown":
			w.WriteHeader(http.StatusNoContent)
			once.Do(shutdown)
		case "dirs":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(ctl.Dirs())
		case "close":
			var req closeRequest
			if err := decode(r, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if !ctl.Close(req.Dir) {
				http.Error(w, "not served: "+req.Dir, http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "open":
			var req OpenRequest
			if err := decode(r, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			reply, release, done, err := ctl.Open(req)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(reply)
			if req.Background {
				return
			}
			defer release()
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-done:
			}
		}
	})
}

func decode(r *http.Request, v any) error {
	d := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("gh-mini could not read the request: %w", err)
	}
	return nil
}

// holdClient sends requests the server holds open; one that does not
// answer soon is still told by the timeout of its context.
var holdClient = &http.Client{}

// Opened is a directory a server opened, served while it is held.
type Opened struct {
	OpenReply
	body io.ReadCloser
}

// Wait waits until the server lets go of the directory: it took it away,
// or it stopped.
func (o *Opened) Wait() {
	if o.body != nil {
		_, _ = io.Copy(io.Discard, o.body)
	}
}

// Release lets go of the directory, which the server then stops serving
// unless another holds it too.
func (o *Opened) Release() {
	if o.body != nil {
		o.body.Close()
	}
}

// Open asks the server to open a directory. Unless req.Background, it
// serves it until the Opened is released, or this process ends; ctx tells
// how long to wait for the answer, not for the end.
func (in *Instance) Open(ctx context.Context, req OpenRequest) (*Opened, error) {
	// The request outlives ctx, which only bounds the wait for the answer
	hold, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, cancel)
	res, err := in.send(hold, holdClient, http.MethodPost, "open", req)
	if err != nil {
		cancel()
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		defer cancel()
		defer res.Body.Close()
		return nil, replyError(res)
	}
	o := &Opened{body: closer{res.Body, cancel}}
	err = json.NewDecoder(bufio.NewReader(io.LimitReader(res.Body, 1<<20))).Decode(&o.OpenReply)
	if !stop() || err != nil {
		o.Release()
		if err == nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("%s: %w", in.URL, err)
	}
	if req.Background {
		o.Release()
		o.body = nil
	}
	return o, nil
}

// closer closes a body and cancels the request it is of.
type closer struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c closer) Close() error {
	c.cancel()
	return c.ReadCloser.Close()
}

// Dirs asks the server for the directories it serves.
func (in *Instance) Dirs(ctx context.Context) ([]Served, error) {
	res, err := in.do(ctx, http.MethodGet, "dirs")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, replyError(res)
	}
	var dirs []Served
	if err := json.NewDecoder(res.Body).Decode(&dirs); err != nil {
		return nil, fmt.Errorf("%s: %w", in.URL, err)
	}
	return dirs, nil
}

// ErrNotServed tells a directory the server does not serve.
var ErrNotServed = errors.New("not served")

// CloseDir asks the server to stop serving a directory.
func (in *Instance) CloseDir(ctx context.Context, dir string) error {
	res, err := in.send(ctx, client, http.MethodPost, "close", closeRequest{Dir: dir})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return ErrNotServed
	}
	return replyError(res)
}

// replyError is what the server told was wrong.
func replyError(res *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if msg := strings.TrimSpace(string(b)); msg != "" {
		return errors.New(msg)
	}
	return errors.New(res.Status)
}
