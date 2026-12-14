# wsl-docker-viewer

Docker Desktop 없이 **WSL 안에 직접 설치한 Docker Engine**(plain `dockerd`)을 위한 작은 웹 UI입니다. 컨테이너 목록, 로그, 그리고 **각 컨테이너가 어느 Git 저장소·브랜치·커밋에서 왔는지**를 보여 줍니다. Go 정적 바이너리 하나(약 5.5 MB)로 동작하고 메모리는 약 11–15 MB를 씁니다.

[English README](README.md)

![로그 화면](docs/logs.ko.png)

## 기능

- **컨테이너 목록**: 실행 중·정지된 컨테이너를 모두 보여 줍니다. 항목은 이름, 이미지(태그), 상태·헬스, 시작 시각, 게시 포트(누르면 브라우저로 열림), 그리고 선택하면 CPU·메모리입니다.
- **Compose 그룹**: `com.docker.compose.project` 기준으로 묶고 프로젝트 작업 디렉터리를 함께 보여 줍니다. 그룹은 접을 수 있고, Compose 밖 컨테이너는 *단독 컨테이너*로 묶입니다.
- **로그**: 마지막 N줄 보기, SSE 실시간 따라가기(follow), 검색 필터(일치 부분 강조), 타임스탬프 표시 전환, 줄바꿈을 지원합니다. stderr 줄은 빨간색으로 표시합니다.
- **연결 저장소**(컨테이너별):
  - Compose 라벨: project, service, `project.working_dir`, `project.config_files`
  - 바인드 마운트 소스 경로
  - 위 경로들에서 상위로 올라가며 가장 가까운 `.git`을 찾아 다음을 보여 줍니다: 저장소 경로, 원격, 현재 브랜치(또는 detached HEAD), HEAD 짧은 해시·제목·날짜, 작업 트리 변경 여부
  - 이미지 라벨(`org.opencontainers.image.source`, `org.opencontainers.image.revision` 등과 `org.label-schema.vcs-*`)
  - 찾지 못하면 **확인 못 함**으로 표시하고, 검사한 경로를 함께 보여 줍니다. 추정해서 채우지 않습니다.
- **시작·정지·재시작** 버튼. **삭제·제거·prune 기능은 일부러 넣지 않았습니다.**
- **엔진 꺼짐 안내**: 소켓에 연결할 수 없으면 화면에 그렇다고 알리고 엔진을 켜는 방법을 보여 줍니다.
- 영어·한국어 UI(브라우저 언어를 따르며 `?lang=ko` 또는 `?lang=en`으로 바꿀 수 있음), 라이트·다크 테마.

![저장소 화면](docs/source.ko.png)

## 설치

WSL 배포판 안에서 실행하는 Linux용 빌드가 필요합니다.

**go install** (Go 1.20 이상):

```sh
go install github.com/the-build/wsl-docker-viewer@latest
# 바이너리 위치: $(go env GOPATH)/bin
```

**릴리즈 바이너리**: GitHub Releases에서 `wsl-docker-viewer-linux-amd64` 또는 `-linux-arm64`를 내려받은 뒤 다음을 실행합니다.

```sh
chmod +x wsl-docker-viewer-linux-amd64
sha256sum -c SHA256SUMS --ignore-missing
```

**소스 빌드**:

```sh
git clone https://github.com/the-build/wsl-docker-viewer.git
cd wsl-docker-viewer
make build          # ./wsl-docker-viewer
make dist           # dist/ 에 linux/amd64, linux/arm64 빌드와 SHA256SUMS 생성
```

## 실행

WSL에서 실행합니다.

```sh
./wsl-docker-viewer
```

그다음 Windows 브라우저에서 <http://localhost:8765>를 엽니다. WSL이 localhost를 Windows로 전달해 줍니다.

실행하는 사용자가 Docker 소켓을 읽을 수 있어야 합니다(보통 `docker` 그룹 소속). 엔진이 꺼져 있으면 먼저 `sudo service docker start` 등으로 켭니다.

### 옵션

| 플래그 | 기본값 | 의미 |
|---|---|---|
| `-addr` | `127.0.0.1:8765` | 바인딩 주소 |
| `-socket` | `/var/run/docker.sock` (`DOCKER_HOST`가 `unix://…`이면 그 값) | Docker Engine 소켓 |
| `-git` | `git` | 저장소 상태를 읽을 git 실행 파일 |
| `-allow-host` | | 추가로 허용할 `Host` 헤더 이름(쉼표로 구분) |
| `-version` | | 버전을 출력하고 종료 |

URL 파라미터(북마크용): `?q=<필터>`, `?lang=en|ko`, `?stats=1`, `?ts=1`, `?lf=<로그 필터>`, `#c=<컨테이너>&tab=logs|source|info`

### WSL 시작 시 자동 실행(선택)

뷰어는 시스템 설정을 스스로 바꾸지 않습니다. 원한다면 다음 두 방법 중 하나를 쓸 수 있습니다.

- **systemd 사용자 서비스**(`/etc/wsl.conf`에 `systemd=true`가 설정된 경우): `~/.config/systemd/user/wsl-docker-viewer.service`를 만듭니다.

  ```ini
  [Unit]
  Description=wsl-docker-viewer

  [Service]
  ExecStart=%h/go/bin/wsl-docker-viewer
  Restart=on-failure

  [Install]
  WantedBy=default.target
  ```

  그다음 `systemctl --user enable --now wsl-docker-viewer`를 실행합니다.

- **셸 프로필**: `~/.profile`에 다음 줄을 넣습니다.

  ```sh
  pgrep -x wsl-docker-view >/dev/null || (nohup ~/go/bin/wsl-docker-viewer >/tmp/wsl-docker-viewer.log 2>&1 &)
  ```

  (`pgrep -x`는 15자로 잘린 프로세스 이름과 비교합니다.)

열린 세션이 없으면 WSL이 배포판을 종료할 수 있습니다. 이때 뷰어도 dockerd와 함께 멈춥니다.

## 동작 원리

- **유닉스 소켓으로 Docker Engine API 호출**: Go 표준 라이브러리만 씁니다(`net/http`가 `unix:///var/run/docker.sock`에 연결). 호출하는 API는 `/containers/json`, `/containers/{id}/json`, `/containers/{id}/logs`, `/containers/{id}/stats?one-shot=1`, `/images/{id}/json`, `POST /containers/{id}/start|stop|restart`입니다. 외부 Go 모듈은 없습니다.
- **가벼운 폴링**: 탭이 보일 때만 목록을 4초마다 갱신합니다. inspect 결과는 캐시해 두고 상태·헬스가 바뀐 컨테이너만 다시 조회합니다. CPU·메모리는 해당 열을 켰을 때만 5초 간격으로 가져오며, CPU%는 두 샘플의 차이로 계산합니다.
- **로그**: `timestamps=1`로 받아 stdout/stderr 다중화 스트림(또는 TTY 원시 스트림)을 풀고, 묶음 단위로 SSE로 보냅니다. 탭을 닫으면 Docker 요청도 취소됩니다. 브라우저에는 최대 20,000줄만 유지합니다.
- **Git 탐색**: Compose 작업 디렉터리, Compose 파일, 바인드 소스 경로마다 상위로 올라가며 `.git`을 찾습니다. 그다음 `GIT_OPTIONAL_LOCKS=0`과 `core.fsmonitor=false`로 읽기 전용 git 명령을 실행합니다: `rev-parse`, `remote -v`, `symbolic-ref`, `log -1`, `status --porcelain`. 결과는 30초 캐시합니다. `git status`는 30초가 지나면 "확인 못 함"으로 표시합니다. 원격 URL에 들어 있는 자격 증명은 가립니다.
- **UI**: `index.html` 한 장을 바이너리에 내장했고 순수 JavaScript로 만들었습니다. 프레임워크와 빌드 도구는 쓰지 않습니다.

## 보안 주의

- 기본 바인딩은 **127.0.0.1**입니다. 포트에 접근할 수 있는 사람은 누구나 컨테이너를 시작·정지·재시작할 수 있으니 `-addr 0.0.0.0:…`은 신중히 쓰세요. 루프백이 아닌 주소에 바인딩하면 경고를 출력합니다.
- Docker 소켓 접근 권한은 사실상 호스트 root 권한입니다. 뷰어는 실행한 사용자의 권한을 그대로 씁니다.
- `Host` 헤더가 예상과 다르면 거부합니다(DNS 리바인딩 방지). 상태를 바꾸는 요청은 전용 헤더와 같은 출처의 `Origin`이 있어야 하므로 다른 웹페이지가 대신 보낼 수 없습니다. 엄격한 CSP를 적용했고, 로그 내용은 항상 HTML이 아닌 텍스트로 넣습니다.
- 삭제·제거·prune·exec 기능은 일부러 넣지 않았습니다.

## 제한 사항

- 유닉스 소켓으로 연결하는 로컬 엔진 하나만 대상입니다. TCP/TLS 엔진, 원격 컨텍스트, Swarm, Kubernetes는 지원하지 않습니다.
- Git 탐색은 뷰어를 실행한 사용자가 읽을 수 있는 경로만 봅니다. 이미지에 `COPY`로만 들어간 소스는 OCI 소스 라벨이 없으면 알 수 없습니다.
- Windows에서 만든 git worktree는 `.git` 파일이 `C:/…` 경로를 가리킵니다. Linux git은 이 경로를 따라가지 못하므로 저장소 정보 대신 git 오류가 표시됩니다.
- 아주 큰 저장소나 `/mnt/c` 위의 저장소는 `git status`가 느릴 수 있습니다. 30초가 넘으면 작업 트리 상태를 "확인 못 함"으로 표시합니다.
- 이미지·볼륨·네트워크 화면은 없습니다.
- WSL 2의 Ubuntu 22.04, Docker Engine 28.1(API 1.49)에서 시험했습니다. stats의 `one-shot`은 API 1.41 이상이 필요합니다.

## 비교

각 도구의 공식 문서에 적힌 내용만 정리했습니다. **n/s**는 "아래 출처에 언급 없음"이라는 뜻이며 "없다"는 뜻이 아닙니다. wsl-docker-viewer 수치는 표 아래에 적은 방법으로 실측했습니다.

| | **wsl-docker-viewer** | Docker Desktop | Portainer CE | lazydocker | Dozzle | ctop | Rancher Desktop |
|---|---|---|---|---|---|---|---|
| WSL 배포판 안의 plain `dockerd` 사용 | 예(만든 목적) | 아니오. 자체 `docker-desktop` 배포판을 쓰고, WSL 배포판에 직접 설치한 Docker Engine은 제거하라고 안내함 [1] | n/s. WSL 설치 가이드는 Docker Desktop을 전제로 하며, 소켓을 마운트한 컨테이너로 실행 [5] | n/s(Docker 소켓 사용) [8] | n/s(컨테이너에 소켓 마운트) [11][12] | n/s(`DOCKER_HOST` 사용) [14] | n/s. 자체 엔진(dockerd 또는 containerd) 내장 [15] |
| 설치 형태·의존성 | 정적 바이너리 하나. 저장소 정보용 `git`은 선택 | 데스크톱 앱(Windows는 WSL 2 또는 Docker VMM 백엔드) [2] | `docker run`으로 실행하는 컨테이너 이미지 [5] | 바이너리, 패키지 매니저, 컨테이너 이미지 [8] | 컨테이너 이미지(`FROM scratch`) [11] | 바이너리, 패키지, 컨테이너 이미지 [13] | Electron 데스크톱 앱 [15] |
| 크기·메모리 | 바이너리 5.5 MB(linux/amd64). RSS는 대기 시 약 11 MB, 로그를 따라가는 중 약 14 MB | n/s | n/s | n/s | 이미지 "7 MB compressed" [11] | n/s | n/s |
| UI | 웹 | 데스크톱 GUI | 웹 | 터미널(TUI) | 웹 | 터미널(TUI) | 데스크톱 GUI |
| 실시간 로그 | 예(SSE follow, 필터, 타임스탬프) | 예(실시간) [3] | 자동 새로고침 옵션 [7] | 예 [8] | 예 [11] | 예 [13] | 예, 자동 갱신(실험적 기능으로 표시) [16] |
| 컨테이너 → Git 저장소·브랜치·커밋 | 예 | n/s | n/s | n/s | n/s | n/s | n/s |
| Compose 프로젝트 그룹 | 예 | 예 [3] | "Stacks" [6] | Services 패널 [9] | 예, 스택 이름 기준 [10] | n/s | 예 [16] |
| 시작·정지·재시작 | 예 | 예 [3] | 시작·정지 [7] | 예 [9] | 예, `--enable-actions`를 켠 경우 [12] | n/s | 예 [16] |
| 파괴적 작업(삭제·제거·prune) | **일부러 없음** | 컨테이너 삭제 [3] | 컨테이너 제거 [7] | 제거, prune [8][9] | 제거, 켠 경우 [12] | n/s | 삭제 [16] |
| 라이선스 | MIT | 독점 라이선스(Docker Subscription Service Agreement). 소규모 기업·개인·교육·비상업 오픈소스는 무료 [4] | zlib [6] | MIT [8] | MIT [11] | MIT [13] | Apache-2.0 [15] |

wsl-docker-viewer 측정 방법: `make build`로 빌드했습니다(Go 1.20, `-trimpath -s -w`, `CGO_ENABLED=0`). RSS는 `/proc/<pid>/status`의 `VmRSS` 값입니다. 측정 환경은 WSL 2의 Docker 28.1.1이며 컨테이너는 18개(실행 중 7개)였습니다. "대기"는 막 시작한 직후입니다. "로그를 따라가는 중"은 브라우저 탭 하나를 열어 목록 폴링과 CPU·메모리 표시를 켜고, 로그 하나를 60초 동안 따라간 상태입니다(최대 `VmHWM` 14.9 MB).

출처(2026-12-14 확인): [README.md의 출처 목록](README.md#comparison)과 같습니다.

## 데모 프로젝트로 해 보기

`examples/demo`에는 작은 Compose 프로젝트가 있습니다. 바인드 마운트와 OCI 소스 라벨이 붙은 웹 서버, 그리고 stdout·stderr로 로그를 쓰는 worker로 구성됩니다.

```sh
cd examples/demo
DEMO_REVISION=$(git rev-parse HEAD) docker compose up -d --build
# 뷰어로 확인한 뒤:
docker compose down
```

## 라이선스

MIT. [LICENSE](LICENSE)를 참고하세요.
