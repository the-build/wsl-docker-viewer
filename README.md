# wsl-docker-viewer

A small web UI for the Docker Engine you installed **inside WSL** (plain `dockerd`, no Docker Desktop). It lists your containers, streams their logs, and shows **which Git repository, branch and commit each container comes from**. It's one static Go binary of about 5.5 MB and uses about 11–15 MB of RAM.

[한국어 README](README.ko.md)

![Logs view](docs/logs.png)

## Features

- **Containers**: running and stopped containers with name, image:tag, state and health, start time, published ports (links open in your browser), and optional CPU and memory.
- **Compose grouping**: containers are grouped by `com.docker.compose.project` and show the project working directory. Groups can be collapsed. Containers outside Compose are listed under *Standalone containers*.
- **Logs**: tail the last N lines, follow live over Server-Sent Events, filter with match highlighting, toggle timestamps, wrap lines. stderr lines are shown in red.
- **Source repository** for each container:
  - Compose labels: project, service, `project.working_dir` and `project.config_files`.
  - Bind mount source paths.
  - The viewer walks up from each of those paths to the nearest `.git` and shows the repository path, remotes, current branch (or detached HEAD), HEAD short hash, subject and date, and whether the working tree has changes.
  - Image labels such as `org.opencontainers.image.source` and `org.opencontainers.image.revision`, plus the `org.label-schema.vcs-*` labels.
  - When nothing is found it says **Not determined** and lists the paths it checked. It never guesses.
- **Start, stop and restart** buttons. There is deliberately **no delete, remove or prune**.
- **Engine down notice**: if the socket can't be reached, the page says so and tells you how to start the engine.
- English and Korean UI (follows the browser language; override with `?lang=en` or `?lang=ko`). Light and dark themes.

| Source | Not determined | Engine down |
|---|---|---|
| ![Source](docs/source.png) | ![Not determined](docs/source-not-found.png) | ![Engine down](docs/engine-down.png) |

## Install

You need a Linux build, run inside your WSL distro.

**go install** (Go 1.20 or later):

```sh
go install github.com/the-build/wsl-docker-viewer@latest
# The binary lands in $(go env GOPATH)/bin
```

**Release binary**: download `wsl-docker-viewer-linux-amd64` or `-linux-arm64` from the GitHub Releases page, then:

```sh
chmod +x wsl-docker-viewer-linux-amd64
sha256sum -c SHA256SUMS --ignore-missing
```

**From source**:

```sh
git clone https://github.com/the-build/wsl-docker-viewer.git
cd wsl-docker-viewer
make build          # ./wsl-docker-viewer
make dist           # dist/ with linux/amd64 and linux/arm64 builds plus SHA256SUMS
```

## Run

In WSL:

```sh
./wsl-docker-viewer
```

Then open <http://localhost:8765> in your Windows browser. WSL forwards localhost to Windows.

Your user must be able to read the Docker socket, usually by being in the `docker` group. If the engine is stopped, start it first, for example with `sudo service docker start`.

### Options

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `127.0.0.1:8765` | Listen address. |
| `-socket` | `/var/run/docker.sock` (or `DOCKER_HOST` if it is `unix://…`) | Docker Engine socket. |
| `-git` | `git` | git executable used to read repository state. |
| `-allow-host` | | Extra `Host` header names to accept, comma separated. |
| `-version` | | Print the version and exit. |

URL parameters, useful for bookmarks: `?q=<filter>`, `?lang=en|ko`, `?stats=1`, `?ts=1`, `?lf=<log filter>`, and `#c=<container>&tab=logs|source|info`.

### Start automatically (optional)

The viewer changes nothing on your system by itself. If you want it to run whenever WSL starts, here are two common options.

- **systemd user service**, if `systemd=true` is set in `/etc/wsl.conf`. Create `~/.config/systemd/user/wsl-docker-viewer.service`:

  ```ini
  [Unit]
  Description=wsl-docker-viewer

  [Service]
  ExecStart=%h/go/bin/wsl-docker-viewer
  Restart=on-failure

  [Install]
  WantedBy=default.target
  ```

  Then run `systemctl --user enable --now wsl-docker-viewer`.

- **Shell profile**: add this line to `~/.profile`:

  ```sh
  pgrep -x wsl-docker-view >/dev/null || (nohup ~/go/bin/wsl-docker-viewer >/tmp/wsl-docker-viewer.log 2>&1 &)
  ```

  (`pgrep -x` matches the 15-character process name.)

WSL may shut a distro down when no session is open. In that case the viewer stops along with dockerd.

## How it works

- **Docker Engine API over the unix socket.** It uses only the Go standard library (`net/http` dialing `unix:///var/run/docker.sock`). It calls `/containers/json`, `/containers/{id}/json`, `/containers/{id}/logs`, `/containers/{id}/stats?one-shot=1`, `/images/{id}/json`, and `POST /containers/{id}/start|stop|restart`. It has no third-party Go modules.
- **Polling, kept small.** The list refreshes every 4 s, and only while the tab is visible. Container inspect results are cached and refetched only when a container's state or health changes. CPU and memory are fetched every 5 s, only while that column is turned on. CPU% is computed from the difference between two samples.
- **Logs.** Logs are fetched with `timestamps=1`. The multiplexed stdout/stderr stream (or the raw TTY stream) is decoded and sent to the browser as Server-Sent Events, in batches. When you close the tab, the Docker request is cancelled. The browser keeps at most 20,000 lines.
- **Git lookup.** For each Compose working directory, Compose file, and bind mount source, the viewer walks up the directory tree to find `.git`. It then runs read-only git commands with `GIT_OPTIONAL_LOCKS=0` and `core.fsmonitor=false`: `rev-parse`, `remote -v`, `symbolic-ref`, `log -1`, and `status --porcelain`. Results are cached for 30 s. `git status` gets 30 s before the result is reported as not determined. Credentials embedded in remote URLs are masked.
- **UI.** One embedded `index.html` with plain JavaScript. There is no framework and no build step.

## Security

- It binds to **127.0.0.1** by default. Anyone who can reach the port can start, stop and restart your containers, so think twice before using `-addr 0.0.0.0:…`. When it is bound to a non-loopback address, it logs a warning.
- Access to the Docker socket is effectively root on the host. The viewer has the same access the user running it has.
- Requests with an unexpected `Host` header are rejected, which protects against DNS rebinding. State-changing requests need a custom header and a same-origin `Origin`, so other web pages can't trigger them. A strict Content Security Policy is set, and log text is always inserted as text, never as HTML.
- There is no delete, remove, prune or exec, by design.

## Limitations

- It is built for one local engine over a unix socket. It does not support TCP/TLS engines, remote contexts, Swarm or Kubernetes.
- The Git lookup only sees paths the viewer's user can read. It cannot see repositories that were only `COPY`'d into an image, unless the image carries OCI source labels.
- Git worktrees created from Windows have a `.git` file pointing at a `C:/…` path. Linux git cannot follow that path, so these show git's error instead of repository details.
- `git status` on very large trees or on `/mnt/c` can be slow. After 30 s the working-tree state shows as not determined.
- It does not show images, volumes or networks.
- Tested with Docker Engine 28.1 (API 1.49) on Ubuntu 22.04 under WSL 2. Stats use `one-shot`, which needs API 1.41 or later.

## Comparison

This section is about what each tool's own documentation says. **n/s** means "not stated in the sources linked below". It does not mean "no". Figures for wsl-docker-viewer were measured as described under the table.

| | **wsl-docker-viewer** | Docker Desktop | Portainer CE | lazydocker | Dozzle | ctop | Rancher Desktop |
|---|---|---|---|---|---|---|---|
| Works with plain `dockerd` inside a WSL distro | Yes (its purpose) | No: uses its own `docker-desktop` distro and recommends removing a Docker Engine installed in the WSL distro [1] | n/s. The WSL guide assumes Docker Desktop; it runs as a container with the socket mounted [5] | n/s (talks to the Docker socket) [8] | n/s (socket mounted into the container) [11][12] | n/s (uses `DOCKER_HOST`) [14] | n/s. Ships its own engine (dockerd or containerd) [15] |
| Install form / dependencies | Single static binary. `git` is optional, for repository details | Desktop app (WSL 2 or Docker VMM backend on Windows) [2] | Container image, run with `docker run` [5] | Binary, package managers or container image [8] | Container image (`FROM scratch`) [11] | Binary, packages or container image [13] | Electron desktop app [15] |
| Size / memory | 5.5 MB binary (linux/amd64); about 11 MB RSS idle, about 14 MB with logs following | n/s | n/s | n/s | "7 MB compressed" image [11] | n/s | n/s |
| UI | Web | Desktop GUI | Web | Terminal (TUI) | Web | Terminal (TUI) | Desktop GUI |
| Live logs | Yes (SSE follow, filter, timestamps) | Yes, in real time [3] | Auto-refresh option [7] | Yes [8] | Yes [11] | Yes [13] | Yes, auto-updating (marked experimental) [16] |
| Container → Git repository / branch / commit | Yes | n/s | n/s | n/s | n/s | n/s | n/s |
| Compose project grouping | Yes | Yes [3] | "Stacks" [6] | Services panel [9] | Yes, by stack name [10] | n/s | Yes [16] |
| Start / stop / restart | Yes | Yes [3] | Start and stop [7] | Yes [9] | Yes, after opt-in `--enable-actions` [12] | n/s | Yes [16] |
| Destructive operations (delete, remove, prune) | **None by design** | Delete containers [3] | Remove containers [7] | Remove, prune [8][9] | Remove, after opt-in [12] | n/s | Delete [16] |
| License | MIT | Proprietary, Docker Subscription Service Agreement; free for small businesses, personal, education, non-commercial OSS [4] | zlib [6] | MIT [8] | MIT [11] | MIT [13] | Apache-2.0 [15] |

How the wsl-docker-viewer figures were measured: built with `make build` (Go 1.20, `-trimpath -s -w`, `CGO_ENABLED=0`). RSS is `VmRSS` from `/proc/<pid>/status`, with 18 containers, 7 of them running, on Docker 28.1.1 in WSL 2. "Idle" means just started. "Following" means one browser tab open with the list polling, CPU and memory enabled, and one log followed for 60 s (peak `VmHWM` 14.9 MB).

Sources, checked 2026-12-14:

1. Docker Desktop, WSL: <https://docs.docker.com/desktop/features/wsl/>
2. Docker Desktop overview: <https://docs.docker.com/desktop/>
3. Docker Desktop, containers view: <https://docs.docker.com/desktop/use-desktop/container/>
4. Docker Desktop license: <https://docs.docker.com/subscription/desktop-license/>
5. Portainer CE install on WSL / Docker Desktop: <https://docs.portainer.io/start/install-ce/server/docker/wsl>
6. Portainer repository (license) and stacks: <https://github.com/portainer/portainer>, <https://docs.portainer.io/user/docker/stacks>
7. Portainer containers (view, remove, logs): <https://docs.portainer.io/user/docker/containers/view>, <https://docs.portainer.io/user/docker/containers/remove>, <https://docs.portainer.io/user/docker/containers/logs>
8. lazydocker README: <https://github.com/jesseduffield/lazydocker>
9. lazydocker keybindings: <https://github.com/jesseduffield/lazydocker/blob/master/docs/keybindings/Keybindings_en.md>
10. Dozzle container groups: <https://dozzle.dev/guide/container-groups>
11. Dozzle README: <https://github.com/amir20/dozzle>
12. Dozzle getting started and actions: <https://dozzle.dev/guide/getting-started>, <https://dozzle.dev/guide/actions>
13. ctop README: <https://github.com/bcicen/ctop>
14. ctop connectors: <https://github.com/bcicen/ctop/blob/master/_docs/connectors.md>
15. Rancher Desktop docs and repository: <https://docs.rancherdesktop.io/>, <https://github.com/rancher-sandbox/rancher-desktop>
16. Rancher Desktop containers UI: <https://docs.rancherdesktop.io/ui/containers>

## Try it with the demo project

`examples/demo` has a small Compose project: a web server with a bind mount and OCI source labels, plus a worker that writes to stdout and stderr.

```sh
cd examples/demo
DEMO_REVISION=$(git rev-parse HEAD) docker compose up -d --build
# ...open the viewer, then:
docker compose down
```

## License

MIT. See [LICENSE](LICENSE).
