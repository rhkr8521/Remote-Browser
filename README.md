# Remote Browser

## 설치 (Ubuntu, Debian)

저장소를 한 번 등록합니다.

```bash
curl -fsSL https://rhkr8521.github.io/Remote-Browser/key.gpg | sudo tee /usr/share/keyrings/remote-browser.gpg >/dev/null
```

```bash
echo "deb [signed-by=/usr/share/keyrings/remote-browser.gpg] https://rhkr8521.github.io/Remote-Browser stable main" | sudo tee /etc/apt/sources.list.d/remote-browser.list
```

설치하고 시작합니다. Docker가 없으면 함께 설치됩니다.

```bash
sudo apt update && sudo apt install remote-browser
```

```bash
sudo remote-browser setup
```

비밀번호와 포트를 정하면 접속 주소가 표시됩니다. 처음에는 이미지와 Chrome을 내려받느라 몇 분 걸릴 수 있습니다.

### 관리

| 명령 | 하는 일 |
| --- | --- |
| `sudo remote-browser status` | 상태와 접속 주소 보기 |
| `sudo remote-browser restart` | 다시 시작. 이때 Chrome도 최신으로 업데이트 |
| `sudo remote-browser password` | 비밀번호 바꾸기 |
| `sudo remote-browser gpu on` | Chrome 화면도 GPU로 그리기 (끄려면 `off`) |
| `sudo remote-browser config` | 설정 편집 |
| `sudo remote-browser logs` | 로그 보기 |
| `sudo apt upgrade` | remote-browser 업데이트 |
| `sudo apt purge remote-browser` | 삭제. 브라우저 데이터는 `sudo docker volume rm remote-browser`로 지움 |

## Docker로 직접 설치

다른 리눅스 배포판에서는 이 저장소를 받아 `.env.example`을 `.env`로 복사하고 비밀번호를 정한 뒤 실행합니다.

```bash
docker compose up -d
```

### GPU 사용 (선택)

apt로 설치하면 GPU를 자동으로 연결해 영상 인코딩에 씁니다. 시작할 때 속도를 재서 60fps를 낼 수 있을 때만 쓰고, 쓰지 않으면 그 이유를 **디버그 정보**에 표시합니다. 느려도 GPU를 쓰려면 설정에서 `ENCODER=vaapi`(NVIDIA는 `nvenc`)로 바꾸세요. 그만큼 영상 해상도가 낮아집니다.

- **Intel, AMD:** 따로 할 일이 없습니다.
- **NVIDIA:** 서버에 NVIDIA 드라이버가 있어야 합니다. `setup`이 카드를 감지하면 필요한 도구(nvidia-container-toolkit)를 설치할지 묻습니다. 이미 설정을 마쳤다면 `sudo remote-browser nvidia`를 실행하세요.

**Chrome 화면도 GPU로 그리기:** 기본은 CPU입니다. 영상 인코딩이 이미 GPU로 되고 있고 4K처럼 큰 창에서 프레임이 낮으면 `sudo remote-browser gpu on`(Compose는 `CHROME_GPU=true`)으로 켜 보세요. 1080p이거나 인코딩을 CPU로 할 때는 차이가 거의 없습니다. Intel, AMD GPU만 되고, GPU로 그리지 못하면 자동으로 CPU로 돌아갑니다. 유튜브 영상 디코딩은 계속 CPU가 합니다.

Compose에서 Intel, AMD GPU는 다음과 같이 연결합니다.

```bash
docker compose -f compose.yml -f compose.gpu.yml up -d
```

## 외부에서 접속하기

- 포트 하나만 엽니다: `8080` **TCP와 UDP 모두**. UDP가 막혀 있으면 TCP로 자동 전환됩니다.
- 인터넷에 공개할 때는 반드시 HTTPS를 쓰세요. 같은 포트로 `https://<서버 주소>:8080` 접속이 됩니다. 기본 인증서는 자체 서명이라 경고가 뜨며, 정식 인증서는 `TLS_CERT`, `TLS_KEY`에 파일 경로를 지정하거나 Caddy 같은 프록시를 앞에 둡니다.
- 프록시를 쓸 때는 `TRUST_PROXY=true`로 하고, 영상용 `8080` 포트(TCP/UDP)는 프록시를 거치지 않고 직접 열어 둡니다. 프록시는 `Host` 헤더를 그대로 넘겨야 합니다.
- HTTP만 통과시키는 터널(Cloudflare Tunnel 등)로는 화면이 나오지 않습니다.

## 사용법

- 화면 아래 가운데의 초록색 선에 마우스를 올리면 전체 화면, 소리 조절, 디버그 정보, 로그아웃 버튼이 나옵니다. 소리 크기는 내 브라우저에서만 바뀝니다.
- **디버그 정보**에서 화질, fps, GPU 가속 여부, 서버 CPU, 네트워크 상태를 볼 수 있습니다. 영상이 버벅거리면 `원격 Chrome`과 `내 화면`의 fps, `서버 CPU`를 먼저 확인하세요.
- 서버가 버거우면 Chrome 크기는 그대로 두고 인코더 설정, 영상 해상도, 프레임 순서로 자동으로 낮추고, 여유가 생기면 각각 따로 되돌립니다. 화면이 멈춰 있을 때는 원래 해상도로 보냅니다. Chrome이 60fps를 그리지 못하면 해상도를 지키고 낼 수 있는 프레임(30~55fps)에 맞춥니다. 동영상을 전체 화면으로 보는 동안에는 Chrome도 보내는 크기로만 그려 부담을 줄입니다.
- 한글은 내 컴퓨터의 입력기로 조합한 뒤 완성된 글자가 전송됩니다.
- 복사와 붙여넣기는 양방향으로 됩니다(텍스트만).
- `Ctrl+T`, `Ctrl+W` 같은 키는 HTTPS로 접속해 전체 화면으로 바꾸면 원격으로 전달됩니다(Chrome, Edge).
- 여러 명이 동시에 접속하면 **같은 화면을 함께** 보고 조작합니다.

## 설정

apt로 설치했다면 `sudo remote-browser config`, Compose는 `.env`에서 바꿉니다. 모든 항목은 [.env.example](.env.example)에 설명과 함께 있습니다. 그 밖에 `docker run -e`로 줄 수 있는 값: `PASSWORD_FILE`(비밀번호 파일), `AUDIO_BITRATE`(kbps, 기본 160), `CHROME_FLAGS`(Chrome 추가 옵션), `DEBUG=1`(내부 로그 표시).

방문 기록과 로그인 상태는 `/data` 볼륨에 남습니다. 모두 지우려면 `sudo remote-browser reset`(Compose는 `docker compose down -v`)을 실행합니다.

## 보안

- 로그인하지 않으면 화면과 입력 모두 서버에서 차단됩니다. 5번 틀리면 30초부터 최대 15분까지 잠깁니다.
- 로그인한 사람은 이 서버가 접근할 수 있는 내부망에도 브라우저로 접근할 수 있습니다. 믿는 사람에게만 비밀번호를 알려 주세요.
- `seccomp=unconfined`는 Chrome이 자체 샌드박스를 만들기 위해 필요합니다. 대신 서버와 Chrome은 권한이 전혀 없는 일반 사용자로 실행됩니다. 이 옵션이 없으면 Chrome 샌드박스가 꺼지므로 빼지 마세요.
- Chrome은 이미지에 들어 있지 않습니다. 시작할 때마다 Google 공식 저장소에서 서명을 확인하고 최신 버전을 받습니다. 오래 켜 두었다면 가끔 다시 시작해 주세요.

## 개발과 배포

이 PC에서 빌드: `docker build -t remote-browser .`

- `main`에 올리면 [자동 빌드](.github/workflows/release.yml)가 실제 x64와 arm64 서버에서 이미지를 만들고 시험합니다.
- `v0.1.0`처럼 버전 태그를 올리면 이미지와 apt 저장소까지 배포하고, 두 플랫폼에서 apt 설치를 검증합니다.
- 처음 한 번은 `packaging/setup-signing-key.sh <계정/저장소>`로 서명 키를 만들고, 저장소 설정의 Pages에서 Source를 GitHub Actions로 바꿔야 합니다.

## 구조

| 위치 | 역할 |
| --- | --- |
| `server/stream.go` | WebRTC 전송, 화질 자동 조절 |
| `server/encoder.go` | 인코더 속도 측정과 선택 |
| `server/gst.c` | 화면·소리 캡처와 인코딩 (GStreamer) |
| `server/convert.c` | 색 변환과 축소 (libyuv) |
| `server/input.go` | 키보드, 마우스, 한글, 클립보드, 커서 |
| `server/auth.go` | 로그인과 세션 |
| `server/listen.go` | HTTP, HTTPS, WebRTC를 포트 하나로 처리 |
| `server/monitor.go` | 서버 상태 측정, 부하에 따른 화질 조절 |
| `server/desktop.go` | 가상 화면, 소리, Chrome 실행과 복구 |
| `docker/chrome-update.sh` | Chrome 내려받기와 업데이트 |
| `packaging/` | apt 패키지와 저장소 만들기 |
| `server/web/` | 브라우저에서 보이는 화면 |
