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

비밀번호와 포트를 정하고 2단계 인증을 켤지 고르면 접속 주소가 표시됩니다. 처음에는 이미지와 Chrome을 내려받느라 몇 분 걸릴 수 있습니다.

### 관리

명령어 화면과 로그는 서버의 시스템 언어가 한국어면 한국어로, 그 외에는 영어로 나옵니다. 영어 서버에서 처음 설정하면 원격 Chrome의 언어도 영어, 시간대는 서버와 같게 정해집니다(`BROWSER_LANG`, `TZ`).

| 명령 | 하는 일 |
| --- | --- |
| `sudo remote-browser status` | 상태와 접속 주소 보기 |
| `sudo remote-browser restart` | 다시 시작. 이때 Chrome도 최신으로 업데이트 |
| `sudo remote-browser password` | 비밀번호 바꾸기 (다른 계정은 뒤에 아이디) |
| `sudo remote-browser 2fa on` | 2단계 인증 켜기 (끄려면 `off`, 다른 계정은 뒤에 아이디) |
| `sudo remote-browser user` | 계정 목록 보기 |
| `sudo remote-browser user add <아이디>` | 계정 추가 (지우려면 `remove`) |
| `sudo remote-browser gpu on` | Chrome과 앱 화면도 GPU로 그리기 (끄려면 `off`) |
| `sudo remote-browser workspace <폴더>` | Claude가 다룰 서버 폴더 연결 (끊으려면 `off`) |
| `sudo remote-browser lan off` | 원격 Chrome과 앱의 내부망 접근 차단 (허용은 `on`) |
| `sudo remote-browser cloudflare` | Cloudflare 터널로 접속할 때 영상 중계 설정 (끄려면 `off`) |
| `sudo remote-browser config` | 설정 편집 |
| `sudo remote-browser logs` | 로그를 실시간으로 보기 |
| `sudo remote-browser logs login` | 로그인 성공과 실패, 차단, 접속 기록 (`logs all`은 전체) |
| `sudo remote-browser blocked` | 차단된 주소 보기 |
| `sudo remote-browser unblock <주소>` | 차단 해제 (모두 풀려면 `all`) |
| `sudo apt upgrade` | remote-browser 업데이트. 새 버전이 정상으로 켜지면 이전 버전의 이미지는 저절로 지웁니다 |
| `sudo apt purge remote-browser` | 삭제. 브라우저 데이터는 `sudo docker volume rm remote-browser`로 지움 |

### 계정 여러 개

계정마다 **따로 켜지는 Chrome**을 씁니다. 방문 기록, 로그인 상태, 다운로드, 화면이 서로 분리되고, 다른 계정의 화면과 파일은 볼 수 없습니다.

```bash
sudo remote-browser user add kim
```

- 계정을 추가하면 로그인 화면에 아이디 칸이 생깁니다. 처음에 만든 기본 계정의 아이디는 `admin`이고, 설정의 `LOGIN_USER`로 바꿀 수 있습니다.
- 추가한 계정의 Chrome은 처음 접속할 때 켜지고, 그 뒤로 계속 실행됩니다. 동시에 쓰는 계정이 늘어난 만큼 메모리와 CPU를 더 씁니다.
- Claude와 카카오톡은 기본 계정에서만 쓸 수 있습니다.
- `sudo remote-browser user remove kim`은 그 계정의 브라우저 데이터까지 지웁니다.
- Compose에서는 `printf '%s' '비밀번호' | docker compose exec -T -u app browser remote-browser user add kim`으로 추가합니다.

### 2단계 인증

비밀번호와 함께 Google Authenticator 같은 앱의 6자리 번호를 묻습니다. `setup`에서 켜거나, 나중에 `sudo remote-browser 2fa on`을 실행하고 표시된 QR 코드를 앱으로 찍으세요. 계정마다 따로 켭니다. 휴대폰을 잃어버리면 서버에서 `sudo remote-browser 2fa off`로 끕니다. 서버와 휴대폰의 시각이 맞아야 합니다.

## Docker로 직접 설치

다른 리눅스 배포판에서는 이 저장소를 받아 `.env.example`을 `.env`로 복사하고 비밀번호를 정한 뒤 실행합니다.

```bash
docker compose up -d
```

### GPU 사용 (선택)

apt로 설치하면 GPU를 자동으로 연결해 영상 인코딩에 씁니다. 시작할 때 속도를 재서 60fps를 낼 수 있을 때만 쓰고, 쓰지 않으면 그 이유를 **디버그 정보**에 표시합니다. 느려도 GPU를 쓰려면 설정에서 `ENCODER=vaapi`(NVIDIA는 `nvenc`)로 바꾸세요. 그만큼 영상 해상도가 낮아집니다.

- **Intel, AMD:** 따로 할 일이 없습니다.
- **NVIDIA:** 서버에 NVIDIA 드라이버가 있어야 합니다. `setup`이 카드를 감지하면 필요한 도구(nvidia-container-toolkit)를 설치할지 묻습니다. 이미 설정을 마쳤다면 `sudo remote-browser nvidia`를 실행하세요.

**화면도 GPU로 그리기:** 기본은 CPU입니다. 영상 인코딩이 이미 GPU로 되고 있고 4K처럼 큰 창에서 프레임이 낮으면 `sudo remote-browser gpu on`(Compose는 `CHROME_GPU=true`)으로 켜 보세요. 1080p이거나 인코딩을 CPU로 할 때는 차이가 거의 없습니다. Intel, AMD GPU만 되고, GPU로 그리지 못하면 자동으로 CPU로 돌아갑니다. 유튜브 영상 디코딩은 계속 CPU가 합니다. 켜면 Chrome, Claude, 카카오톡에 모두 적용됩니다. 카카오톡은 글자와 창을 CPU로 그리고, 앱이 Direct3D로 그리는 부분에만 GPU를 씁니다.

Compose에서 Intel, AMD GPU는 다음과 같이 연결합니다.

```bash
docker compose -f compose.yml -f compose.gpu.yml up -d
```

## 외부에서 접속하기

- 포트 하나만 엽니다: `8080` **TCP와 UDP 모두**. UDP가 막혀 있으면 TCP로 자동 전환됩니다.
- 인터넷에 공개할 때는 반드시 HTTPS를 쓰세요. 같은 포트로 `https://<서버 주소>:8080` 접속이 됩니다. 기본 인증서는 자체 서명이라 경고가 뜨며, 정식 인증서는 `TLS_CERT`, `TLS_KEY`에 파일 경로를 지정하거나 Caddy 같은 프록시를 앞에 둡니다.
- 이 서버에서 실행한 프록시를 쓸 때는 `TRUST_PROXY=true`로, 프록시가 다른 PC나 컨테이너에 있으면 `TRUST_PROXY=192.168.0.10`처럼 그 주소(대역도 가능)로 합니다. 그 밖의 곳에서 보낸 `X-Forwarded-For`는 무시합니다. 영상용 `8080` 포트(TCP/UDP)는 프록시를 거치지 않고 직접 열어 둡니다. 프록시는 `Host` 헤더를 그대로 넘겨야 합니다.
- Cloudflare Tunnel처럼 웹페이지만 전달하는 터널로는 화면이 나오지 않습니다. 아래처럼 영상 중계를 함께 설정하세요.

### 포트를 열 수 없을 때: Cloudflare Tunnel + TURN

스타링크처럼 공인 IP가 없는 곳에서도 도메인 주소만으로 접속할 수 있습니다. 웹페이지는 터널로, 영상과 소리는 Cloudflare TURN으로 전달됩니다. Cloudflare에 연결된 도메인이 필요합니다. TURN은 월 1,000GB까지 무료이고 그 뒤로는 GB당 $0.05입니다(최고 화질로 시간당 약 5GB). 최신 요금은 [Cloudflare 문서](https://developers.cloudflare.com/realtime/turn/faq/)에서 확인하세요.

1. [Cloudflare 대시보드](https://dash.cloudflare.com)의 **Networking → Tunnels**에서 터널을 만들고, 화면에 나온 설치 명령을 서버에서 실행합니다.
2. 그 터널의 **Routes → Add route → Published application**에서 쓸 주소를 정하고, **Service URL**에 `http://localhost:8080`(포트를 바꿨다면 그 번호)을 넣습니다.
3. 대시보드의 **Realtime**에서 TURN 키를 만듭니다. Turn Token ID와 API Token이 나옵니다.
4. 서버에서 `sudo remote-browser cloudflare`를 실행하고 두 값을 넣습니다. 접속한 사람의 주소를 구분하도록 `TRUST_PROXY`도 함께 켜집니다.

Compose는 `.env`에 `TURN_KEY_ID`, `TURN_KEY_API_TOKEN`, `TRUST_PROXY=true`를 넣습니다. 서버와 같은 내부망에서 접속하면 도메인 주소를 써도 영상은 중계를 거치지 않고 바로 연결됩니다(Compose는 `PUBLIC_IP`에 서버의 내부 주소를 적어야 합니다). 인터넷에 공개되므로 비밀번호는 길게 정하세요. [Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/)를 앞에 두면 허용한 사람만 로그인 화면을 볼 수 있습니다.

## 사용법

- 메뉴는 평소에 숨어 있습니다. **PC에서는 마우스를 오른쪽 아래 구석으로 가져가면** 단추가 나오고, 누르면 앱 전환, 소리 조절, 전체 화면, 디버그 정보, 로그아웃이 있는 패널이 열립니다. 패널 바깥을 누르면 닫힙니다. 소리 크기는 내 브라우저에서만 바뀝니다.
- 메뉴의 **디버그**에서 화질, fps, GPU 가속 여부, 서버 CPU, 네트워크 상태를 볼 수 있습니다. 영상이 버벅거리면 `원격 Chrome`과 `내 화면`의 fps, `서버 CPU`를 먼저 확인하세요.
- 서버가 버거우면 Chrome 크기는 그대로 두고 인코더 설정, 영상 해상도, 프레임 순서로 자동으로 낮추고, 여유가 생기면 각각 따로 되돌립니다. 화면이 멈춰 있을 때는 원래 해상도로 보냅니다. Chrome이 60fps를 그리지 못하면 해상도를 지키고 낼 수 있는 프레임(30~55fps)에 맞춥니다. 동영상을 전체 화면으로 보는 동안에는 Chrome도 보내는 크기로만 그려 부담을 줄입니다.
- 한글은 내 컴퓨터의 입력기로 조합하며, 조합 중인 글자도 원격 입력창에 바로 보입니다.
- 복사와 붙여넣기는 양방향으로 됩니다(텍스트만).
- `Ctrl+T`, `Ctrl+W` 같은 키는 HTTPS로 접속해 전체 화면으로 바꾸면 원격으로 전달됩니다(Chrome, Edge).
- Chrome 창을 모두 닫거나 최소화했다면 화면 가운데의 **Chrome 열기**나 메뉴에서 **Chrome**을 누르세요. 닫은 Chrome은 다시 열 때까지 꺼져 있습니다.
- 휴대폰과 태블릿에서는 화면을 건드리면 오른쪽 가장자리에 손잡이가 3초 동안 나옵니다. 누르거나 안쪽으로 밀면 메뉴가 열립니다. 손가락으로 밀면 스크롤, 길게 누르면 오른쪽 클릭, 길게 누른 채 움직이면 끌기(글자 선택 등)입니다. 키보드는 원격 주소창이나 입력창을 누르면 열리고, 비밀번호 칸처럼 자동으로 열리지 않는 곳에서는 메뉴의 **키보드**를 누르세요.
- 같은 계정으로 여러 명이 접속하면 **같은 화면을 함께** 보고 조작합니다. 따로 쓰려면 계정을 추가하세요.

## 다운로드와 업로드

원격 Chrome에서 받은 파일은 **접속한 브라우저의 다운로드**로 바로 저장되고, 사이트의 "파일 선택"을 누르면 **내 PC의 파일 선택 창**이 열립니다.

- 파일은 서버에 다 받아진 뒤 내 PC로 보내집니다. 다 보낸 파일은 10분 뒤 서버에서 지웁니다. 중간에 끊기면 다시 접속했을 때 받고, 아무도 받지 않은 파일은 7일 뒤 지웁니다.
- 올린 파일은 사이트가 언제 읽을지 알 수 없어 서버에 24시간 두었다가 지웁니다. remote-browser를 다시 시작하면 바로 지웁니다.
- 같은 계정으로 여러 명이 접속했으면 마지막으로 클릭하거나 키를 누른 사람에게 갑니다.
- 폴더를 올리면 원격 Chrome이 한 번 더 확인합니다. **업로드**를 누르세요.
- 웹페이지 저장(`Ctrl+S`)은 그림까지 담은 `.mhtml` 파일 하나로 받습니다.
- http로 접속하면 내 브라우저가 "안전하지 않은 다운로드"라고 막을 수 있습니다. 그때는 https로 접속하세요.
- **Claude와 카카오톡도 같습니다.** 앱에서 파일을 첨부하면 내 PC의 파일 선택 창이 열리고, 저장하면 내 PC로 받습니다. 서버에 있는 파일을 고르려면 안내 카드의 **서버 파일**을 누르세요. Claude Code의 작업 폴더처럼 폴더를 고르는 창은 서버의 폴더를 보여 줍니다.
- 앱이 묻지 않고 저장하는 파일(Claude의 `~/Downloads`, 카카오톡의 받은 파일 폴더)은 앱에 남겨 두고 내 PC로도 보냅니다. 카카오톡으로 보내는 파일 이름에 `:`나 `?`처럼 Windows에서 쓸 수 없는 글자가 있으면 `_`로 바꿉니다.
- 파일이 오가지 않게 하려면 설정에서 `FILES=off`(Compose는 `FILES=false`)로 바꾸세요. `AUTH=false`면 자동으로 꺼집니다.

## Apps: Claude 데스크톱

메뉴에서 **Claude**를 누르면 화면이 Claude 데스크톱 앱(채팅, Claude Code)으로 바뀝니다. 같은 메뉴에서 **Chrome**을 누르거나 앱의 창을 최소화하면 Chrome으로 돌아옵니다. 최소화한 창은 화면 아래의 안내나 메뉴의 앱 이름을 누르면 다시 열립니다.

- 처음 한 번 Anthropic 공식 저장소에서 내려받습니다(약 200MB, 설치하면 약 700MB). 이후에는 앱을 켤 때마다 최신 버전인지 확인합니다.
- 로그인 화면은 원격 Chrome에 열리고, 끝나면 앱으로 돌아옵니다. Claude Code를 쓰려면 Claude 유료 구독 등이 필요합니다.
- 다른 화면을 보거나 접속이 끊겨도 앱은 계속 실행됩니다. 메뉴의 **종료**를 누르거나 remote-browser를 다시 시작하면 멈춥니다.
- 파일은 컨테이너의 `~/workspace`에 두세요. 서버의 프로젝트를 다루려면 `sudo remote-browser workspace /home/me/projects`(Compose는 `WORKSPACE`)로 폴더를 하나 연결합니다. 앱에서는 같은 `workspace`로 보입니다. 연결한 폴더의 파일은 실제로 바뀌므로 git 등으로 백업해 두세요.
- 컨테이너에는 git, python3, ripgrep 등 기본 도구만 있습니다. 서버에 설치된 프로그램은 쓸 수 없고, 가상머신이 필요한 Cowork도 쓸 수 없습니다. 앱의 소리와 마이크도 지원하지 않습니다.
- 앱을 켜면 메모리를 1GB 이상 더 씁니다. 메모리가 4GB보다 적은 기기에서는 권하지 않습니다.

## Apps: 카카오톡 (x64만)

메뉴에서 **카카오톡**을 누르면 Windows용 카카오톡이 열립니다. 리눅스용이 없어 [Wine](https://www.winehq.org/)으로 실행하며, **카카오가 공식으로 지원하는 방법이 아닙니다.** 카카오톡이 업데이트되면 갑자기 안 될 수 있습니다.

- 처음 한 번 Wine(약 220MB)은 Debian 공식 저장소에서, 카카오톡(약 90MB)은 카카오 공식 서버에서 받습니다. 설치하면 약 800MB를 씁니다. 카카오의 전자 서명이 없는 파일은 설치하지 않습니다. 이후에는 앱을 켤 때마다 최신 버전인지 확인합니다.
- **PC용 카카오톡은 한 대에서만 로그인할 수 있어, 다른 PC의 카카오톡이 로그아웃될 수 있습니다.**
- **기본 계정으로 접속한 사람은 모두 대화를 볼 수 있습니다.** 여러 명이 비밀번호를 함께 쓴다면 계정을 나누세요.
- 창을 닫으면 Chrome으로 돌아오고 카카오톡은 계속 켜져 있습니다. 메뉴에서 다시 누르면 창이 열리고, **종료**를 누르거나 remote-browser를 다시 시작하면 꺼집니다.
- **받은 파일은 내 PC로 보낸 뒤에도 서버의 받은 파일 폴더에 남습니다.** 정리하려면 카카오톡 창 바깥의 빈 곳을 오른쪽 클릭(휴대폰은 길게 누르기)해 **받은 파일 모두 지우기**를 누르세요. 아직 내 PC로 보내지 않은 파일은 지우지 않습니다. 같은 메뉴에서 폴더를 열어 볼 수도 있습니다.
- **폴더 창에서 파일을 다시 받으려면** 파일을 하나 또는 여러 개(Ctrl+클릭) 고르고 오른쪽 클릭해 **내 PC로 다운로드**를 누르세요. 폴더는 받을 수 없습니다.
- **새 메시지를 브라우저 알림으로 받으려면** 카카오톡 창 바깥의 빈 곳을 오른쪽 클릭해 **새 메시지 알림 켜기**를 누르세요. 다른 탭이나 창, Chrome 화면을 보고 있을 때 알려 주고, 알림을 누르면 카카오톡으로 돌아옵니다. `https` 주소로 접속해야 하고 원격 브라우저 탭은 열어 두어야 합니다. 카카오톡이 띄운 알림 창이나 채팅 목록에서 새 숫자가 생긴 대화를 사진으로 붙여 보낸 사람과 내용을 보여 줍니다. 사진은 저장하지 않고, 알림을 켠 브라우저로만 보냅니다. **카카오톡 창에 채팅 목록을 열어 두세요.** 창을 닫거나 최소화하면 목록을 볼 수 없어 알림이 오지 않을 수 있습니다. 알림을 켜면 바로 시험 알림이 뜨므로, 보이지 않으면 그 기기의 알림 설정을 확인하세요. Mac처럼 알림에 사진을 넣지 못하는 곳에서는 새 메시지가 왔다는 것만 나옵니다. 카카오톡 설정에서 알림을 껐거나 대화방 알림을 끈 경우에는 오지 않습니다.
- **창이 안 보이면** 화면 아래의 안내나 메뉴의 카카오톡을 누르세요. 최소화하거나 다른 창에 가려진 창을 모두 꺼내 겹치지 않게 놓습니다.
- 접속한 모니터의 배율(최대 200%)에 맞춰 또렷하게 그립니다. 배율은 카카오톡을 켤 때 정해지므로, 배율이 다른 기기로 옮겨 왔다면 메뉴에서 종료했다가 다시 여세요.
- 글자로 쓰는 이모지(😀)는 흑백으로 나옵니다. Wine이 색 있는 글꼴을 그리지 못하기 때문입니다.
- 사진과 파일은 내 PC와 주고받을 수 있습니다([다운로드와 업로드](#다운로드와-업로드)). 소리와 통화, 파일을 끌어다 놓기는 지원하지 않습니다. 글자는 복사해서 붙여 넣을 수 있고, 대화의 링크는 원격 Chrome에서 열립니다.
- 켜 두면 메모리를 약 500MB 더 씁니다. arm64(라즈베리파이 등)에서는 메뉴에 나오지 않습니다.

## 설정

apt로 설치했다면 `sudo remote-browser config`, Compose는 `.env`에서 바꿉니다. 모든 항목은 [.env.example](.env.example)에 설명과 함께 있습니다. 그 밖에 `docker run -e`로 줄 수 있는 값: `PASSWORD_FILE`(비밀번호 파일), `AUDIO_BITRATE`(kbps, 기본 160), `CHROME_FLAGS`(Chrome 추가 옵션), `DEBUG=1`(내부 로그 표시).

방문 기록, 로그인 상태, 앱(Claude, 카카오톡)과 기본 작업 폴더는 `/data` 볼륨에 남습니다. 모든 계정의 브라우저 데이터를 지우려면 `sudo remote-browser reset`을 실행합니다. 계정과 2단계 인증, 차단 목록은 남습니다. Compose의 `docker compose down -v`는 계정까지 모두 지웁니다.

## 보안

- 로그인하지 않으면 화면과 입력 모두 서버에서 차단됩니다.
- **로그인을 5번 틀린 주소(IP)는 직접 풀 때까지 차단됩니다.** 비밀번호가 맞아도 들어올 수 없고, 다시 시작해도 유지됩니다. `sudo remote-browser unblock <주소>`로 풉니다(Compose는 `docker compose exec -u app browser remote-browser unblock <주소>`). 틀린 2단계 인증 번호도 같이 셉니다. 맞게 로그인하면 그 계정으로 틀린 횟수만 지워지고, 24시간 동안 틀리지 않으면 처음부터 셉니다.
- 비밀번호를 아는 사람이 여러 주소에서 2단계 인증 번호를 10번 틀리면 그 계정의 로그인이 잠깁니다. `sudo remote-browser blocked`에 `2fa:<아이디>`로 나오고, 같은 `unblock` 명령으로 풉니다.
- 같은 공유기를 쓰는 사람들은 밖에서 보면 주소가 같아 함께 차단됩니다. Caddy, Nginx, Cloudflare 터널 뒤에서 쓴다면 `TRUST_PROXY=true`로 바꿔야 접속한 사람의 주소를 구분합니다. 서버에 IPv6 주소로 접속하면 Docker가 주소를 바꿔 모두 한 주소로 보일 수 있습니다. 그래서 apt로 설치하고 `TRUST_PROXY`를 켜면 밖에서는 IPv4로만 직접 접속할 수 있습니다. Compose에서 `TRUST_PROXY`를 켤 때는 `ports`를 `0.0.0.0:8080:8080`처럼 IPv4로 한정하세요.
- 모든 로그는 서버의 `/var/log/remote-browser/`에 날짜와 함께 남습니다. 달마다 나누어 12개월분을 보관합니다. 비밀번호와 방문한 사이트는 기록하지 않습니다. Compose로 설치했다면 `docker compose logs`로 봅니다.
- 로그인한 사람은 이 서버가 접근할 수 있는 내부망에도 브라우저로 접근할 수 있습니다. `sudo remote-browser lan off`로 막을 수 있습니다. 그러면 공유기, NAS, 다른 PC, 이 서버와 다른 컨테이너에 접속할 수 없고 인터넷만 됩니다. DNS 서버에는 이름을 묻는 것만 허용합니다. 공유기 관리 화면이 공인 IP로도 열린다면 공유기에서 따로 막아야 합니다. 이 기능은 apt로 설치했을 때만 쓸 수 있습니다.
- **Apps를 켜 두면 로그인한 사람은 컨테이너 안에서 명령을 실행할 수 있습니다.** 앱은 Chrome이나 다른 앱과 다른 사용자, 다른 가상 화면에서 실행되어 Chrome의 로그인 정보, 화면, 접속 비밀번호를 볼 수 없습니다. Claude가 카카오톡 대화를 읽을 수도 없습니다. 하지만 연결한 폴더에는 접근할 수 있고, 내부망도 `lan off`로 막지 않으면 접근할 수 있습니다. 쓰지 않으면 `APPS=off`로 끄세요(Apps에 Chrome만 남습니다). `AUTH=false`면 자동으로 꺼집니다.
- 로그인과 비밀번호를 맡는 프로그램, 화면을 전달하는 프로그램, 계정마다 켜지는 Chrome, Claude, 카카오톡은 컨테이너 안에서 모두 다른 사용자로 실행되어 서로의 파일과 화면을 볼 수 없습니다. 웹페이지가 Chrome을 뚫더라도 다른 앱의 화면이나 접속 통로에는 닿지 못하게 하려는 것입니다. 추가한 계정의 비밀번호는 되돌릴 수 없는 값으로만 저장합니다. 모두 한 컨테이너 안에 있으므로, 믿을 수 없는 사람에게는 계정 대신 서버를 따로 두세요.
- `seccomp=unconfined`는 Chrome이 자체 샌드박스를 만들기 위해 필요합니다. 대신 접속을 받는 프로그램과 Chrome은 권한이 전혀 없는 일반 사용자로 실행됩니다. root로 남는 것은 이들을 켜고 끄는 작은 프로그램뿐이고 외부 접속을 받지 않습니다. 이 옵션이 없으면 Chrome 샌드박스가 꺼지므로 빼지 마세요.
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
| `server/supervise.go` | 문지기와 계정별 프로그램을 각각 다른 사용자로 실행 |
| `server/chrome.go` | Chrome을 전용 사용자로 켜고 끄기 |
| `server/gate.go` | 문지기: 로그인한 사람을 자기 계정의 프로그램으로 연결 |
| `server/media.go` | 포트 하나로 들어온 영상 연결을 계정별로 나누기 |
| `server/users.go`, `server/qr.go` | 계정, 비밀번호, 2단계 인증 |
| `server/auth.go`, `server/block.go` | 로그인과 세션, 차단 |
| `server/listen.go` | HTTP, HTTPS, WebRTC를 포트 하나로 처리 |
| `server/monitor.go` | 서버 상태 측정, 부하에 따른 화질 조절 |
| `server/apps.go` | 앱(Claude, 카카오톡) 실행과 화면 전환 |
| `server/screen.go` | 가상 화면 하나의 크기와 상태 |
| `server/windows.go` | 카카오톡처럼 창이 여럿인 앱의 창 배치 |
| `ime/im-rb.c`, `server/ime.go` | 조합 중인 한글을 원격 입력창에 보여 주는 입력기 |
| `server/desktop.go` | 가상 화면과 소리 실행과 복구 |
| `ime/rb-shm.c` | 화면을 주고받는 공유 메모리를 다른 사용자가 못 읽게 막기 |
| `ime/rb-type.c` | Wine으로 실행하는 앱에 글자를 넣는 Windows용 도우미 |
| `docker/chrome-update.sh`, `docker/claude-update.sh` | Chrome과 Claude 내려받기와 업데이트 |
| `docker/kakaotalk.sh`, `docker/wine-slim.py` | Wine과 카카오톡 내려받기, 업데이트, 실행 |
| `docker/emoji-font.py`, `docker/wine-emoji.py` | 카카오톡에서 이모지가 보이게 하는 글꼴과 Wine 수정 |
| `packaging/` | apt 패키지와 저장소 만들기 |
| `server/web/` | 브라우저에서 보이는 화면 |
