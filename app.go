package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type App struct {
	docker *Docker
	repos  *RepoProber

	mu       sync.Mutex
	inspects map[string]inspectEntry // container id -> cached inspect
	prev     map[string]cpuSample    // container id -> last CPU sample
}

type inspectEntry struct {
	key  string // State + Status-health; refetch when it changes
	info *apiInspect
}

type cpuSample struct {
	total, system uint64
}

var idRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeErr maps engine/socket failures to a JSON error the UI understands.
func writeErr(w http.ResponseWriter, err error) {
	var ae *APIError
	if errors.As(err, &ae) {
		writeJSON(w, ae.Status, map[string]any{"error": ae.Message})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "engineDown": true})
}

func (a *App) handleEngine(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	v, err := a.docker.Version(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"up": false, "socket": a.docker.sock, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"up": true, "socket": a.docker.sock, "version": v.Version, "apiVersion": v.APIVersion,
		"os": v.Os, "arch": v.Arch, "kernel": v.KernelVersion,
	})
}

// Container is what the list endpoint returns per container.
type Container struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Image      string            `json:"image"`
	ImageID    string            `json:"imageId"`
	State      string            `json:"state"`
	Status     string            `json:"status"`
	Health     string            `json:"health,omitempty"`
	Created    int64             `json:"created"`
	StartedAt  string            `json:"startedAt,omitempty"`
	FinishedAt string            `json:"finishedAt,omitempty"`
	ExitCode   int               `json:"exitCode"`
	Restarts   int               `json:"restarts"`
	Ports      []PortMap         `json:"ports"`
	Compose    *ComposeInfo      `json:"compose,omitempty"`
	Labels     map[string]string `json:"labels"`
}

type PortMap struct {
	IP      string `json:"ip,omitempty"`
	Public  int    `json:"public,omitempty"`
	Private int    `json:"private"`
	Type    string `json:"type"`
}

type ComposeInfo struct {
	Project     string   `json:"project"`
	Service     string   `json:"service,omitempty"`
	WorkingDir  string   `json:"workingDir,omitempty"`
	ConfigFiles []string `json:"configFiles,omitempty"`
	Number      string   `json:"number,omitempty"`
}

func composeOf(labels map[string]string) *ComposeInfo {
	p := labels["com.docker.compose.project"]
	if p == "" {
		return nil
	}
	c := &ComposeInfo{
		Project:    p,
		Service:    labels["com.docker.compose.service"],
		WorkingDir: labels["com.docker.compose.project.working_dir"],
		Number:     labels["com.docker.compose.container-number"],
	}
	for _, f := range strings.Split(labels["com.docker.compose.project.config_files"], ",") {
		if f = strings.TrimSpace(f); f != "" {
			c.ConfigFiles = append(c.ConfigFiles, f)
		}
	}
	return c
}

func healthFromStatus(s string) string {
	switch {
	case strings.Contains(s, "(healthy)"):
		return "healthy"
	case strings.Contains(s, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(s, "(health: starting)"):
		return "starting"
	}
	return ""
}

func (a *App) handleContainers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	list, err := a.docker.List(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}

	// Refresh cached inspect data only for containers whose state changed.
	a.mu.Lock()
	if a.inspects == nil {
		a.inspects = map[string]inspectEntry{}
	}
	seen := map[string]bool{}
	var need []apiContainer
	for _, c := range list {
		seen[c.Id] = true
		if e, ok := a.inspects[c.Id]; !ok || e.key != c.State+"|"+healthFromStatus(c.Status) {
			need = append(need, c)
		}
	}
	for id := range a.inspects {
		if !seen[id] {
			delete(a.inspects, id)
		}
	}
	a.mu.Unlock()

	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, c := range need {
		wg.Add(1)
		go func(c apiContainer) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			info, err := a.docker.Inspect(ctx, c.Id)
			if err != nil {
				return
			}
			a.mu.Lock()
			if a.inspects == nil {
				a.inspects = map[string]inspectEntry{}
			}
			a.inspects[c.Id] = inspectEntry{key: c.State + "|" + healthFromStatus(c.Status), info: info}
			a.mu.Unlock()
		}(c)
	}
	wg.Wait()

	out := make([]Container, 0, len(list))
	a.mu.Lock()
	for _, c := range list {
		name := c.Id[:12]
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		ct := Container{
			ID: c.Id, Name: name, Image: c.Image, ImageID: c.ImageID, State: c.State, Status: c.Status,
			Health: healthFromStatus(c.Status), Created: c.Created, Compose: composeOf(c.Labels),
			Labels: c.Labels, Ports: ports(c.Ports),
		}
		if e, ok := a.inspects[c.Id]; ok {
			ct.StartedAt = e.info.State.StartedAt
			ct.FinishedAt = e.info.State.FinishedAt
			ct.ExitCode = e.info.State.ExitCode
			ct.Restarts = e.info.RestartCount
			if e.info.State.Health != nil && c.State == "running" {
				ct.Health = e.info.State.Health.Status
			}
		}
		out = append(out, ct)
	}
	a.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, out)
}

// ports drops the IPv6 duplicate of each IPv4 binding and sorts.
func ports(in []apiPort) []PortMap {
	seen := map[string]bool{}
	out := []PortMap{}
	for _, p := range in {
		k := strconv.Itoa(p.PublicPort) + "/" + strconv.Itoa(p.PrivatePort) + "/" + p.Type
		if p.PublicPort == 0 {
			k += "/" + p.IP
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, PortMap{IP: p.IP, Public: p.PublicPort, Private: p.PrivatePort, Type: p.Type})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Private != out[j].Private {
			return out[i].Private < out[j].Private
		}
		return out[i].Public < out[j].Public
	})
	return out
}

type StatEntry struct {
	CPU      float64 `json:"cpu"` // percent of one CPU; -1 until a second sample exists
	Mem      uint64  `json:"mem"`
	MemLimit uint64  `json:"memLimit"`
}

func (a *App) handleStats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	list, err := a.docker.List(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}
	res := map[string]StatEntry{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, c := range list {
		if c.State != "running" {
			continue
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			s, err := a.docker.Stats(ctx, id)
			if err != nil {
				return
			}
			e := StatEntry{CPU: -1, Mem: s.MemoryStats.Usage, MemLimit: s.MemoryStats.Limit}
			// Same "used" figure docker stats shows: usage minus page cache.
			if v, ok := s.MemoryStats.Stats["inactive_file"]; ok && v < e.Mem {
				e.Mem -= v
			} else if v, ok := s.MemoryStats.Stats["total_inactive_file"]; ok && v < e.Mem {
				e.Mem -= v
			}
			cur := cpuSample{s.CPUStats.CPUUsage.TotalUsage, s.CPUStats.SystemUsage}
			a.mu.Lock()
			if a.prev == nil {
				a.prev = map[string]cpuSample{}
			}
			if p, ok := a.prev[id]; ok && cur.system > p.system && cur.total >= p.total {
				n := float64(s.CPUStats.OnlineCPUs)
				if n == 0 {
					n = 1
				}
				e.CPU = float64(cur.total-p.total) / float64(cur.system-p.system) * n * 100
			}
			a.prev[id] = cur
			a.mu.Unlock()
			mu.Lock()
			res[id] = e
			mu.Unlock()
		}(c.Id)
	}
	wg.Wait()
	a.mu.Lock()
	for id := range a.prev {
		if _, ok := res[id]; !ok {
			delete(a.prev, id)
		}
	}
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, res)
}

// handleContainer routes /api/containers/{id}/{logs|source|start|stop|restart}.
func (a *App) handleContainer(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/containers/"), "/")
	if len(parts) != 2 || !idRe.MatchString(parts[0]) {
		http.NotFound(w, r)
		return
	}
	id, op := parts[0], parts[1]
	switch op {
	case "logs":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		a.streamLogs(w, r, id)
	case "source":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		a.handleSource(w, r, id)
	case "start", "stop", "restart":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		changed, err := a.docker.Action(ctx, id, op)
		if err != nil {
			writeErr(w, err)
			return
		}
		a.mu.Lock()
		a.inspects = nil // id may be a name; just refetch everything once
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changed": changed})
	default:
		http.NotFound(w, r)
	}
}
