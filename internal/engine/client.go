// Package engine is a small Docker Engine API client built on the standard
// library. It covers only the calls momus needs.
package engine

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Label marks every resource momus creates, so that clean can find them.
const Label = "io.github.phuoctmse.momus"

type Client struct {
	hc  *http.Client
	ver string
}

// APIError is a non-2xx answer from the daemon.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

func IsNotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// New connects to the local daemon. Only unix sockets are supported.
func New(ctx context.Context) (*Client, error) {
	sock := "/var/run/docker.sock"
	if h := os.Getenv("DOCKER_HOST"); h != "" {
		p, ok := strings.CutPrefix(h, "unix://")
		if !ok {
			return nil, fmt.Errorf("DOCKER_HOST=%s: only unix:// is supported", h)
		}
		sock = p
	}
	c := &Client{hc: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/_ping", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach Docker at %s: %w", sock, err)
	}
	res.Body.Close()
	if c.ver = res.Header.Get("Api-Version"); c.ver == "" {
		return nil, errors.New("Docker did not report an API version")
	}
	return c, nil
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	u := "http://docker/v" + c.ver + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 && res.StatusCode != http.StatusNotModified {
		defer res.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		var m struct{ Message string }
		if json.Unmarshal(raw, &m) != nil || m.Message == "" {
			m.Message = strings.TrimSpace(string(raw))
		}
		return nil, &APIError{res.StatusCode, m.Message}
	}
	return res, nil
}

func (c *Client) call(ctx context.Context, method, path string, q url.Values, body, out any) error {
	res, err := c.do(ctx, method, path, q, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}

type Healthcheck struct{ Test []string }

type Image struct {
	ID     string `json:"Id"`
	Config struct {
		User         string
		Env          []string
		Volumes      map[string]struct{}
		ExposedPorts map[string]struct{}
		Healthcheck  *Healthcheck
	}
}

func (c *Client) Image(ctx context.Context, ref string) (Image, error) {
	var im Image
	err := c.call(ctx, http.MethodGet, "/images/"+ref+"/json", nil, nil, &im)
	return im, err
}

func (c *Client) CreateVolume(ctx context.Context, name string) error {
	return c.call(ctx, http.MethodPost, "/volumes/create", nil,
		map[string]any{"Name": name, "Labels": map[string]string{Label: "1"}}, nil)
}

func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.call(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), url.Values{"force": {"1"}}, nil, nil)
}

type Mount struct {
	Type, Source, Target string
}

type Spec struct {
	Name, Image, User, Network string
	Env                        []string
	Mounts                     []Mount
}

func (c *Client) Create(ctx context.Context, s Spec) (string, error) {
	body := map[string]any{
		"Image": s.Image, "Env": s.Env, "User": s.User,
		"Labels":     map[string]string{Label: "1"},
		"HostConfig": map[string]any{"NetworkMode": s.Network, "Mounts": s.Mounts},
	}
	var out struct{ Id string }
	err := c.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {s.Name}}, body, &out)
	return out.Id, err
}

func (c *Client) Start(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodPost, "/containers/"+id+"/start", nil, nil, nil)
}

// Stop sends the image's stop signal and kills the container after grace.
func (c *Client) Stop(ctx context.Context, id string, grace time.Duration) error {
	q := url.Values{"t": {fmt.Sprint(int(grace.Seconds()))}}
	return c.call(ctx, http.MethodPost, "/containers/"+id+"/stop", q, nil, nil)
}

// Remove deletes a container together with its anonymous volumes.
func (c *Client) Remove(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, "/containers/"+id, url.Values{"force": {"1"}, "v": {"1"}}, nil, nil)
}

type Container struct {
	ID    string `json:"Id"`
	State struct {
		Running  bool
		ExitCode int
		Error    string
		Pid      int
		Health   *struct{ Status string }
	}
	Mounts []struct{ Type, Name, Destination string }
}

func (c *Client) Inspect(ctx context.Context, id string) (Container, error) {
	var ct Container
	err := c.call(ctx, http.MethodGet, "/containers/"+id+"/json", nil, nil, &ct)
	return ct, err
}

// UIDs returns the user IDs that the container's processes run as.
func (c *Client) UIDs(ctx context.Context, id string) ([]string, error) {
	var out struct {
		Titles    []string
		Processes [][]string
	}
	if err := c.call(ctx, http.MethodGet, "/containers/"+id+"/top", url.Values{"ps_args": {"-eo pid,uid"}}, nil, &out); err != nil {
		return nil, err
	}
	seen, uids := map[string]bool{}, []string{}
	for _, p := range out.Processes {
		if len(p) >= 2 && !seen[p[1]] {
			seen[p[1]] = true
			uids = append(uids, p[1])
		}
	}
	return uids, nil
}

type Change struct {
	Path string
	Kind int // 0 modified, 1 added, 2 deleted
}

func (c *Client) Changes(ctx context.Context, id string) ([]Change, error) {
	var out []Change
	err := c.call(ctx, http.MethodGet, "/containers/"+id+"/changes", nil, nil, &out)
	return out, err
}

// IsDir reports whether path is a directory inside the container.
func (c *Client) IsDir(ctx context.Context, id, path string) (bool, error) {
	res, err := c.do(ctx, http.MethodHead, "/containers/"+id+"/archive", url.Values{"path": {path}}, nil)
	if err != nil {
		return false, err
	}
	res.Body.Close()
	raw, err := base64.StdEncoding.DecodeString(res.Header.Get("X-Docker-Container-Path-Stat"))
	if err != nil {
		return false, err
	}
	var st struct{ Mode uint32 }
	if err := json.Unmarshal(raw, &st); err != nil {
		return false, err
	}
	return fs.FileMode(st.Mode).IsDir(), nil
}

// Tally counts what is stored under a path.
type Tally struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Tally reads path as a tar stream from the daemon, so it needs neither a
// shell in the image nor root on the host.
func (c *Client) Tally(ctx context.Context, id, path string) (Tally, error) {
	var t Tally
	res, err := c.do(ctx, http.MethodGet, "/containers/"+id+"/archive", url.Values{"path": {path}}, nil)
	if err != nil {
		return t, err
	}
	defer res.Body.Close()
	tr := tar.NewReader(res.Body)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return t, nil
		}
		if err != nil {
			return t, err
		}
		if h.Typeflag == tar.TypeReg {
			t.Files++
			t.Bytes += h.Size
		}
	}
}

type ExecResult struct {
	Code    int
	Output  string
	Missing bool // the command itself is not in the image
}

func (c *Client) Exec(ctx context.Context, id string, argv []string) (ExecResult, error) {
	var ex struct{ Id string }
	if err := c.call(ctx, http.MethodPost, "/containers/"+id+"/exec", nil,
		map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": argv}, &ex); err != nil {
		return ExecResult{}, err
	}
	res, err := c.do(ctx, http.MethodPost, "/exec/"+ex.Id+"/start", nil, map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		if missing(err.Error()) {
			return ExecResult{Code: 127, Output: err.Error(), Missing: true}, nil
		}
		return ExecResult{}, err
	}
	out, err := demux(res.Body)
	res.Body.Close()
	if err != nil {
		return ExecResult{}, err
	}
	var st struct{ ExitCode int }
	if err := c.call(ctx, http.MethodGet, "/exec/"+ex.Id+"/json", nil, nil, &st); err != nil {
		return ExecResult{}, err
	}
	r := ExecResult{Code: st.ExitCode, Output: strings.TrimSpace(out)}
	r.Missing = (r.Code == 126 || r.Code == 127) && missing(r.Output)
	return r, nil
}

func missing(s string) bool {
	return strings.Contains(s, "executable file not found") || strings.Contains(s, "no such file or directory")
}

func (c *Client) Logs(ctx context.Context, id string, tail int) (string, error) {
	res, err := c.do(ctx, http.MethodGet, "/containers/"+id+"/logs",
		url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {fmt.Sprint(tail)}}, nil)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	return demux(res.Body)
}

// demux joins Docker's multiplexed stdout/stderr stream, keeping 64 KiB.
func demux(r io.Reader) (string, error) {
	var b bytes.Buffer
	var h [8]byte
	for {
		if _, err := io.ReadFull(r, h[:]); err == io.EOF {
			return b.String(), nil
		} else if err != nil {
			return b.String(), err
		}
		n := int64(binary.BigEndian.Uint32(h[4:]))
		keep := min(n, max(0, int64(64<<10-b.Len())))
		if _, err := io.CopyN(&b, r, keep); err != nil {
			return b.String(), err
		}
		if _, err := io.CopyN(io.Discard, r, n-keep); err != nil {
			return b.String(), err
		}
	}
}

// Clean removes everything left behind by interrupted runs.
func (c *Client) Clean(ctx context.Context) (int, error) {
	q := url.Values{"filters": {`{"label":["` + Label + `"]}`}}
	var cs []struct{ Id string }
	qa := url.Values{"all": {"1"}, "filters": q["filters"]}
	if err := c.call(ctx, http.MethodGet, "/containers/json", qa, nil, &cs); err != nil {
		return 0, err
	}
	n := 0
	for _, x := range cs {
		if err := c.Remove(ctx, x.Id); err != nil {
			return n, err
		}
		n++
	}
	var vs struct{ Volumes []struct{ Name string } }
	if err := c.call(ctx, http.MethodGet, "/volumes", q, nil, &vs); err != nil {
		return n, err
	}
	for _, v := range vs.Volumes {
		if err := c.RemoveVolume(ctx, v.Name); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
