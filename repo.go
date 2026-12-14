package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// RepoProber finds the git repository that contains a host path and reads
// its state with the git CLI. It never writes to the repository: optional
// locks are disabled and fsmonitor hooks are turned off.
type RepoProber struct {
	git string

	mu    sync.Mutex
	cache map[string]repoCacheEntry
}

type repoCacheEntry struct {
	at   time.Time
	info RepoInfo
}

func NewRepoProber(git string) *RepoProber {
	return &RepoProber{git: git, cache: map[string]repoCacheEntry{}}
}

type Remote struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type RepoInfo struct {
	Root     string   `json:"root"`
	OK       bool     `json:"ok"`
	Error    string   `json:"error,omitempty"`
	Remotes  []Remote `json:"remotes"`
	Branch   string   `json:"branch,omitempty"`
	Detached bool     `json:"detached,omitempty"`
	Head     string   `json:"head,omitempty"`
	Subject  string   `json:"subject,omitempty"`
	Date     string   `json:"date,omitempty"`
	Dirty    *bool    `json:"dirty"` // nil: could not determine
	DirtyErr string   `json:"dirtyError,omitempty"`
	Changes  int      `json:"changes"`
	Sources  []string `json:"sources"` // which candidates led here
}

// findGitRoot walks up from p until a directory containing .git is found.
// p itself may not exist (a deleted bind source); its ancestors are still checked.
func findGitRoot(p string) string {
	p = filepath.Clean(p)
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		p = filepath.Dir(p)
	}
	for {
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return ""
		}
		p = parent
	}
}

func (rp *RepoProber) run(ctx context.Context, dir string, args ...string) (string, error) {
	full := append([]string{"-C", dir, "-c", "core.fsmonitor=false", "-c", "color.ui=false"}, args...)
	cmd := exec.CommandContext(ctx, rp.git, full...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", &gitError{msg}
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

type gitError struct{ msg string }

func (e *gitError) Error() string { return e.msg }

// redactURL hides credentials embedded in a remote URL.
func redactURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return s
	}
	if _, has := u.User.Password(); has {
		u.User = url.UserPassword(u.User.Username(), "xxxxx")
		return strings.Replace(u.String(), "xxxxx", "***", 1)
	}
	return s
}

// Probe reads the repository state, cached for a short time.
func (rp *RepoProber) Probe(root string) RepoInfo {
	rp.mu.Lock()
	if e, ok := rp.cache[root]; ok && time.Since(e.at) < 30*time.Second {
		rp.mu.Unlock()
		return e.info
	}
	rp.mu.Unlock()

	info := RepoInfo{Root: root, Remotes: []Remote{}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	top, err := rp.run(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		info.Error = err.Error()
	} else {
		info.OK = true
		info.Root = top
		if out, err := rp.run(ctx, root, "remote", "-v"); err == nil {
			seen := map[string]bool{}
			for _, l := range strings.Split(out, "\n") {
				f := strings.Fields(l)
				if len(f) >= 2 && !seen[f[0]] {
					seen[f[0]] = true
					info.Remotes = append(info.Remotes, Remote{Name: f[0], URL: redactURL(f[1])})
				}
			}
		}
		if b, err := rp.run(ctx, root, "symbolic-ref", "--short", "-q", "HEAD"); err == nil && b != "" {
			info.Branch = b
		} else {
			info.Detached = true
		}
		if out, err := rp.run(ctx, root, "log", "-1", "--format=%h%x00%s%x00%cI"); err == nil {
			f := strings.SplitN(out, "\x00", 3)
			if len(f) == 3 {
				info.Head, info.Subject, info.Date = f[0], f[1], f[2]
			}
		}
		// status can be slow on big trees or /mnt/c; give it its own budget.
		sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
		out, err := rp.run(sctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
		scancel()
		if err != nil {
			info.DirtyErr = err.Error()
			if errors.Is(sctx.Err(), context.DeadlineExceeded) {
				info.DirtyErr = "git status timed out (30s)"
			}
		} else {
			n := 0
			for _, e := range strings.Split(out, "\x00") {
				if len(e) > 3 {
					n++
				}
			}
			d := n > 0
			info.Dirty, info.Changes = &d, n
		}
	}

	rp.mu.Lock()
	rp.cache[root] = repoCacheEntry{at: time.Now(), info: info}
	if len(rp.cache) > 256 {
		for k, e := range rp.cache {
			if time.Since(e.at) > time.Minute {
				delete(rp.cache, k)
			}
		}
	}
	rp.mu.Unlock()
	return info
}

type Candidate struct {
	Kind        string `json:"kind"` // compose.working_dir | compose.config_file | bind
	Path        string `json:"path"`
	Destination string `json:"destination,omitempty"`
	Exists      bool   `json:"exists"`
	Repo        string `json:"repo,omitempty"` // git root found by walking up, "" if none
}

type ImageInfo struct {
	Name    string            `json:"name"`
	ID      string            `json:"id"`
	Tags    []string          `json:"tags"`
	Digests []string          `json:"digests"`
	Created string            `json:"created,omitempty"`
	Labels  map[string]string `json:"labels"` // source-related labels only
}

type SourceInfo struct {
	Compose    *ComposeInfo `json:"compose"`
	Mounts     []apiMount   `json:"mounts"`
	Candidates []Candidate  `json:"candidates"`
	Repos      []RepoInfo   `json:"repos"`
	Image      *ImageInfo   `json:"image"`
	ImageError string       `json:"imageError,omitempty"`
}

// Image labels that describe where the image was built from.
var sourceLabelKeys = []string{
	"org.opencontainers.image.source",
	"org.opencontainers.image.revision",
	"org.opencontainers.image.version",
	"org.opencontainers.image.url",
	"org.opencontainers.image.created",
	"org.opencontainers.image.title",
	"org.opencontainers.image.ref.name",
	"org.label-schema.vcs-url",
	"org.label-schema.vcs-ref",
	"org.label-schema.version",
}

func (a *App) handleSource(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	c, err := a.docker.Inspect(ctx, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	res := SourceInfo{Compose: composeOf(c.Config.Labels), Mounts: c.Mounts, Candidates: []Candidate{}, Repos: []RepoInfo{}}
	if res.Mounts == nil {
		res.Mounts = []apiMount{}
	}

	add := func(kind, p, dest string) {
		if p == "" || !filepath.IsAbs(p) {
			return
		}
		_, statErr := os.Stat(p)
		res.Candidates = append(res.Candidates, Candidate{Kind: kind, Path: p, Destination: dest, Exists: statErr == nil, Repo: findGitRoot(p)})
	}
	if res.Compose != nil {
		add("compose.working_dir", res.Compose.WorkingDir, "")
		for _, f := range res.Compose.ConfigFiles {
			add("compose.config_file", f, "")
		}
	}
	for _, m := range c.Mounts {
		if m.Type == "bind" {
			add("bind", m.Source, m.Destination)
		}
	}

	// Probe each distinct repository once.
	byRoot := map[string]*RepoInfo{}
	var order []string
	for _, cd := range res.Candidates {
		if cd.Repo == "" {
			continue
		}
		if _, ok := byRoot[cd.Repo]; !ok {
			ri := a.repos.Probe(cd.Repo)
			ri.Sources = nil
			byRoot[cd.Repo] = &ri
			order = append(order, cd.Repo)
		}
		ri := byRoot[cd.Repo]
		if !contains(ri.Sources, cd.Kind) {
			ri.Sources = append(ri.Sources, cd.Kind)
		}
	}
	for _, k := range order {
		res.Repos = append(res.Repos, *byRoot[k])
	}

	if im, err := a.docker.InspectImage(ctx, c.Image); err == nil {
		ii := &ImageInfo{Name: c.Config.Image, ID: im.Id, Tags: im.RepoTags, Digests: im.RepoDigests, Created: im.Created, Labels: map[string]string{}}
		for _, k := range sourceLabelKeys {
			if v := im.Config.Labels[k]; v != "" {
				ii.Labels[k] = v
			}
		}
		if ii.Tags == nil {
			ii.Tags = []string{}
		}
		if ii.Digests == nil {
			ii.Digests = []string{}
		}
		sort.Strings(ii.Tags)
		res.Image = ii
	} else {
		res.ImageError = err.Error()
	}
	writeJSON(w, http.StatusOK, res)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
