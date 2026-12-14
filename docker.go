package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Docker is a minimal Docker Engine API client over a unix socket.
// It uses the daemon's default API version (unversioned paths).
type Docker struct {
	sock string
	hc   *http.Client
}

func NewDocker(sock string) *Docker {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
	}
	return &Docker{sock: sock, hc: &http.Client{Transport: tr}}
}

// APIError is a non-2xx answer from the engine.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("docker: %d %s", e.Status, e.Message) }

func (d *Docker) do(ctx context.Context, method, path string, q url.Values) (*http.Response, error) {
	u := "http://docker" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		defer resp.Body.Close()
		var m struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if json.Unmarshal(b, &m) != nil || m.Message == "" {
			m.Message = string(b)
		}
		return nil, &APIError{Status: resp.StatusCode, Message: m.Message}
	}
	return resp, nil
}

func (d *Docker) getJSON(ctx context.Context, path string, q url.Values, v any) error {
	resp, err := d.do(ctx, http.MethodGet, path, q)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

// ---- engine API shapes (only the fields we use) ----

type apiPort struct {
	IP          string
	PrivatePort int
	PublicPort  int
	Type        string
}

type apiMount struct {
	Type        string
	Name        string
	Source      string
	Destination string
	RW          bool
}

type apiContainer struct {
	Id      string
	Names   []string
	Image   string
	ImageID string
	Command string
	Created int64
	State   string
	Status  string
	Ports   []apiPort
	Labels  map[string]string
	Mounts  []apiMount
}

type apiInspect struct {
	Id      string
	Name    string
	Created string
	Image   string
	State   struct {
		Status     string
		Running    bool
		ExitCode   int
		StartedAt  string
		FinishedAt string
		Health     *struct{ Status string }
	}
	RestartCount int
	Config       struct {
		Image  string
		Tty    bool
		Labels map[string]string
	}
	Mounts []apiMount
}

type apiImage struct {
	Id          string
	RepoTags    []string
	RepoDigests []string
	Created     string
	Config      struct {
		Labels map[string]string
	}
}

type apiStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs  uint32 `json:"online_cpus"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

type apiVersion struct {
	Version       string
	APIVersion    string
	Os            string
	Arch          string
	KernelVersion string
}

func (d *Docker) Version(ctx context.Context) (*apiVersion, error) {
	var v apiVersion
	return &v, d.getJSON(ctx, "/version", nil, &v)
}

func (d *Docker) List(ctx context.Context) ([]apiContainer, error) {
	var cs []apiContainer
	return cs, d.getJSON(ctx, "/containers/json", url.Values{"all": {"1"}}, &cs)
}

func (d *Docker) Inspect(ctx context.Context, id string) (*apiInspect, error) {
	var c apiInspect
	return &c, d.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/json", nil, &c)
}

func (d *Docker) InspectImage(ctx context.Context, id string) (*apiImage, error) {
	var im apiImage
	return &im, d.getJSON(ctx, "/images/"+url.PathEscape(id)+"/json", nil, &im)
}

func (d *Docker) Stats(ctx context.Context, id string) (*apiStats, error) {
	var s apiStats
	q := url.Values{"stream": {"0"}, "one-shot": {"1"}}
	return &s, d.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/stats", q, &s)
}

// Action runs start, stop or restart. It reports false when the engine
// answered 304 (already in that state).
func (d *Docker) Action(ctx context.Context, id, action string) (bool, error) {
	var q url.Values
	if action == "stop" || action == "restart" {
		q = url.Values{"t": {"10"}}
	}
	resp, err := d.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/"+action, q)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	return resp.StatusCode != http.StatusNotModified, nil
}

// Logs opens the log stream. The caller closes the body.
func (d *Docker) Logs(ctx context.Context, id, tail string, follow bool) (io.ReadCloser, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {tail}}
	if follow {
		q.Set("follow", "1")
	}
	resp, err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs", q)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}
