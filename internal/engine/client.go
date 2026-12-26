package engine

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const Label = "io.github.phuoctmse.momus"

const (
	defaultOwner     = "1"
	labelsField      = "Labels"
	baseURL          = "http://docker" //nolint:revive
	errorBodyLimit   = 64 << 10
	outputLimit      = 64 << 10
	frameHeaderSize  = 8
	frameLengthStart = 4
	stderrStream     = 2
)

const (
	exitCannotRun = 126
	exitNotFound  = 127
)

type Client struct {
	Owner      string
	http       *http.Client
	apiVersion string
}

type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

func IsNotFound(err error) bool {
	var answer *APIError

	return errors.As(err, &answer) && answer.Status == http.StatusNotFound
}

func IsInternalError(err error) bool {
	var answer *APIError

	return errors.As(err, &answer) && answer.Status == http.StatusInternalServerError
}

func New(ctx context.Context) (*Client, error) {
	docker, err := dockerEndpoint()
	if err != nil {
		return nil, err
	}

	client := &Client{Owner: defaultOwner, http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return docker.dial(ctx, docker.address)
		},
	}}}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_ping", nil)
	if err != nil {
		return nil, err
	}

	res, err := client.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach Docker at %s: %w", docker.address, err)
	}

	res.Body.Close()

	client.apiVersion = res.Header.Get("Api-Version")
	if client.apiVersion == "" {
		return nil, errors.New("Docker did not report an API version") //nolint:staticcheck
	}

	return client, nil
}

type Healthcheck struct {
	Test []string `json:"Test"`
}

type ImageConfig struct {
	User         string              `json:"User"`
	Env          []string            `json:"Env"`
	Volumes      map[string]struct{} `json:"Volumes"`
	ExposedPorts map[string]struct{} `json:"ExposedPorts"`
	Healthcheck  *Healthcheck        `json:"Healthcheck"`
}

type Image struct {
	ID           string      `json:"Id"`
	Architecture string      `json:"Architecture"`
	Config       ImageConfig `json:"Config"`
}

func (c *Client) Image(ctx context.Context, ref string) (Image, error) {
	var image Image

	err := c.call(ctx, http.MethodGet, "/images/"+ref+"/json", nil, nil, &image)

	return image, err
}

func (c *Client) CreateVolume(ctx context.Context, name string) error {
	return c.call(ctx, http.MethodPost, "/volumes/create", nil,
		map[string]any{"Name": name, labelsField: c.labels()}, nil)
}

func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.call(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), url.Values{"force": {"1"}}, nil, nil)
}

type Mount struct {
	Type   string `json:"Type"`
	Source string `json:"Source"`
	Target string `json:"Target"`
}

type Spec struct {
	Name, Image, User, Network string
	Env, Command               []string
	Mounts                     []Mount
	ReadOnly                   bool
	CapDrop                    []string
	Memory                     int64
}

type created struct {
	ID string `json:"Id"`
}

func (c *Client) Create(ctx context.Context, spec Spec) (string, error) {
	var container created

	body := map[string]any{
		"Image": spec.Image, "Env": spec.Env, "User": spec.User,
		labelsField: c.labels(),
		"HostConfig": map[string]any{
			"NetworkMode": spec.Network, "Mounts": spec.Mounts,
			"ReadonlyRootfs": spec.ReadOnly, "CapDrop": spec.CapDrop,
			"Memory": spec.Memory, "MemorySwap": spec.Memory,
		},
	}
	if len(spec.Command) > 0 {
		body["Cmd"] = spec.Command
	}

	err := c.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {spec.Name}}, body, &container)
	if err != nil || spec.Memory == 0 {
		return container.ID, err
	}

	return container.ID, c.checkMemoryLimit(ctx, container.ID, spec.Memory)
}

func (c *Client) Start(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodPost, "/containers/"+id+"/start", nil, nil, nil)
}

func (c *Client) Stop(ctx context.Context, id string, killAfter time.Duration) error {
	query := url.Values{"t": {strconv.Itoa(int(killAfter.Seconds()))}}

	return c.call(ctx, http.MethodPost, "/containers/"+id+"/stop", query, nil, nil)
}

func (c *Client) RemoveWithAnonymousVolumes(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, "/containers/"+id, url.Values{"force": {"1"}, "v": {"1"}}, nil, nil)
}

type Health struct {
	Status string `json:"Status"`
}

type ContainerState struct {
	Running   bool      `json:"Running"`
	ExitCode  int       `json:"ExitCode"`
	Error     string    `json:"Error"`
	Health    *Health   `json:"Health"`
	StartedAt time.Time `json:"StartedAt"`
}

type ContainerMount struct {
	Type        string `json:"Type"`
	Name        string `json:"Name"`
	Destination string `json:"Destination"`
}

type HostConfig struct {
	Memory int64 `json:"Memory"`
}

type ContainerConfig struct {
	Image string `json:"Image"`
}

type Container struct {
	ID         string           `json:"Id"`
	Config     ContainerConfig  `json:"Config"`
	State      ContainerState   `json:"State"`
	Mounts     []ContainerMount `json:"Mounts"`
	HostConfig HostConfig       `json:"HostConfig"`
}

func (c *Client) Inspect(ctx context.Context, id string) (Container, error) {
	var container Container

	err := c.call(ctx, http.MethodGet, "/containers/"+id+"/json", nil, nil, &container)

	return container, err
}

type processTable struct {
	Processes [][]string `json:"Processes"`
}

func (c *Client) UIDs(ctx context.Context, id string) ([]string, error) {
	var table processTable

	query := url.Values{"ps_args": {"-eo pid,uid"}}
	if err := c.call(ctx, http.MethodGet, "/containers/"+id+"/top", query, nil, &table); err != nil {
		return nil, err
	}

	seen, uids := map[string]bool{}, []string{}

	for _, process := range table.Processes {
		if len(process) >= 2 && !seen[process[1]] {
			seen[process[1]] = true
			uids = append(uids, process[1])
		}
	}

	return uids, nil
}

type ChangeKind int

const (
	Modified ChangeKind = iota
	Added
	Deleted
)

type Change struct {
	Path string     `json:"Path"`
	Kind ChangeKind `json:"Kind"`
}

func (c *Client) Changes(ctx context.Context, id string) ([]Change, error) {
	var changes []Change

	err := c.call(ctx, http.MethodGet, "/containers/"+id+"/changes", nil, nil, &changes)

	return changes, err
}

type File struct {
	Name     string
	Bytes    int64
	Folder   bool
	UID      int
	Mode     int64
	Modified time.Time
}

func (c *Client) Files(ctx context.Context, id, place string) ([]File, error) {
	res, err := c.do(ctx, http.MethodGet, "/containers/"+id+"/archive", url.Values{"path": {place}}, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	var files []File

	archive := tar.NewReader(res.Body)

	for {
		entry, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}

		if err != nil {
			return nil, err
		}

		if entry.Typeflag == tar.TypeReg || entry.Typeflag == tar.TypeDir {
			files = append(files, File{
				Name: entry.Name, Bytes: entry.Size, Folder: entry.Typeflag == tar.TypeDir,
				UID: entry.Uid, Mode: entry.Mode, Modified: entry.ModTime,
			})
		}
	}
}

type ExecResult struct {
	Code           int
	Output         string
	Stdout, Stderr string
	CommandMissing bool
}

type execState struct {
	ExitCode int `json:"ExitCode"`
}

func (c *Client) Exec(ctx context.Context, id string, argv []string) (ExecResult, error) {
	var exec created

	command := map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": argv}
	if err := c.call(ctx, http.MethodPost, "/containers/"+id+"/exec", nil, command, &exec); err != nil {
		return ExecResult{}, err
	}

	attached := map[string]any{"Detach": false, "Tty": false}

	res, err := c.do(ctx, http.MethodPost, "/exec/"+exec.ID+"/start", nil, attached)
	if err != nil {
		if saysCommandMissing(err.Error()) {
			return ExecResult{Code: exitNotFound, Output: err.Error(), CommandMissing: true}, nil
		}

		return ExecResult{}, err
	}

	printed, err := readStreams(res.Body)
	res.Body.Close()

	if err != nil {
		return ExecResult{}, err
	}

	var state execState
	if err = c.call(ctx, http.MethodGet, "/exec/"+exec.ID+"/json", nil, nil, &state); err != nil {
		return ExecResult{}, err
	}

	result := ExecResult{
		Code:   state.ExitCode,
		Output: strings.TrimSpace(printed.all),
		Stdout: strings.TrimSpace(printed.stdout),
		Stderr: strings.TrimSpace(printed.stderr),
	}
	couldNotRun := result.Code == exitCannotRun || result.Code == exitNotFound
	result.CommandMissing = couldNotRun && saysCommandMissing(result.Output)

	return result, nil
}

func saysCommandMissing(message string) bool {
	return strings.Contains(message, "executable file not found") ||
		strings.Contains(message, "no such file or directory")
}

func (c *Client) Logs(ctx context.Context, id string, tail int) (string, error) {
	return c.printed(ctx, id, strconv.Itoa(tail))
}

type streams struct{ all, stdout, stderr string }

func readStreams(multiplexed io.Reader) (streams, error) {
	var joined, stdout, stderr bytes.Buffer

	err := splitStreams(multiplexed, &joined, &stdout, &stderr)

	return streams{joined.String(), stdout.String(), stderr.String()}, err
}

func splitStreams(multiplexed io.Reader, joined, stdout, stderr *bytes.Buffer) error {
	var header [frameHeaderSize]byte

	for {
		if _, err := io.ReadFull(multiplexed, header[:]); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}

		own := stdout
		if header[0] == stderrStream {
			own = stderr
		}

		length := int64(binary.BigEndian.Uint32(header[frameLengthStart:]))
		kept := min(length, max(0, int64(outputLimit-joined.Len())))

		if _, err := io.CopyN(io.MultiWriter(joined, own), multiplexed, kept); err != nil {
			return err
		}

		if _, err := io.CopyN(io.Discard, multiplexed, length-kept); err != nil {
			return err
		}
	}
}

type volume struct {
	Name string `json:"Name"`
}

type volumeList struct {
	Volumes []volume `json:"Volumes"`
}

func (c *Client) Clean(ctx context.Context) (int, error) {
	var (
		containers []created
		volumes    volumeList
		removed    int
	)

	labelled := `{"label":["` + Label + `"]}`

	query := url.Values{"all": {"1"}, "filters": {labelled}}
	if err := c.call(ctx, http.MethodGet, "/containers/json", query, nil, &containers); err != nil {
		return removed, err
	}

	for _, container := range containers {
		if err := c.RemoveWithAnonymousVolumes(ctx, container.ID); err != nil {
			return removed, err
		}

		removed++
	}

	query = url.Values{"filters": {labelled}}
	if err := c.call(ctx, http.MethodGet, "/volumes", query, nil, &volumes); err != nil {
		return removed, err
	}

	for _, found := range volumes.Volumes {
		if err := c.RemoveVolume(ctx, found.Name); err != nil {
			return removed, err
		}

		removed++
	}

	return removed, nil
}

func (c *Client) printed(ctx context.Context, id, tail string) (string, error) {
	query := url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {tail}}

	res, err := c.do(ctx, http.MethodGet, "/containers/"+id+"/logs", query, nil)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	printed, err := readStreams(res.Body)

	return printed.all, err
}

func (c *Client) labels() map[string]string { return map[string]string{Label: c.Owner} }

func (c *Client) checkMemoryLimit(ctx context.Context, id string, limit int64) error {
	container, err := c.Inspect(ctx, id)
	if err != nil {
		return err
	}

	if container.HostConfig.Memory != limit {
		return errors.New("the memory limit was dropped; Docker cannot limit memory on this machine")
	}

	return nil
}

func (c *Client) call(ctx context.Context, method, path string, query url.Values, body, out any) error {
	res, err := c.do(ctx, method, path, query, body)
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

type content struct {
	kind string
	data io.Reader
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	if body == nil {
		return c.send(ctx, method, path, query, content{})
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	return c.send(ctx, method, path, query, content{"application/json", bytes.NewReader(encoded)})
}

func (c *Client) send(
	ctx context.Context, method, path string, query url.Values, payload content,
) (*http.Response, error) {
	target := baseURL + "/v" + c.apiVersion + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, method, target, payload.data)
	if err != nil {
		return nil, err
	}

	if payload.kind != "" {
		req.Header.Set("Content-Type", payload.kind)
	}

	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}

	if res.StatusCode >= http.StatusMultipleChoices && res.StatusCode != http.StatusNotModified {
		defer res.Body.Close()

		return nil, apiError(res)
	}

	return res, nil
}

type errorBody struct {
	Message string `json:"message"`
}

func apiError(res *http.Response) *APIError {
	var body errorBody

	raw, _ := io.ReadAll(io.LimitReader(res.Body, errorBodyLimit)) //nolint:errcheck
	if json.Unmarshal(raw, &body) != nil || body.Message == "" {
		body.Message = strings.TrimSpace(string(raw))
	}

	return &APIError{res.StatusCode, body.Message}
}
