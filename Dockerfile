FROM golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
RUN apt-get update && apt-get install -y --no-install-recommends libgstreamer1.0-dev libgstreamer-plugins-base1.0-dev libyuv-dev && rm -rf /var/lib/apt/lists/*
WORKDIR /src
# 원격 입력창 안에서 한글을 조합해 보여 주는 GTK 입력기
RUN apt-get update && apt-get install -y --no-install-recommends libgtk-3-dev && rm -rf /var/lib/apt/lists/*
COPY ime/im-rb.c ime/rb-shm.c /ime/
RUN gcc -O2 -Wall -shared -fPIC -o /rb-shm.so /ime/rb-shm.c
# 카카오톡이 한국어로 나오려면 한국어 로캘이 필요하다
RUN apt-get update && apt-get install -y --no-install-recommends locales && rm -rf /var/lib/apt/lists/* && localedef -i ko_KR -f UTF-8 /ko_KR.utf8
RUN gcc -O2 -Wall -Wno-unused-parameter -shared -fPIC -o /im-rb.so /ime/im-rb.c $(pkg-config --cflags --libs gtk+-3.0 gio-unix-2.0)
# Wine으로 실행하는 앱에 글자를 넣는 Windows용 도우미 (x64만)
COPY ime/rb-type.c ime/rb-files.c ime/rb-menu.c /ime/
RUN mkdir /wine; if [ "$(dpkg --print-architecture)" = amd64 ]; then apt-get update && apt-get install -y --no-install-recommends gcc-mingw-w64-x86-64-win32 && rm -rf /var/lib/apt/lists/* && \
    for f in rb-type rb-files; do x86_64-w64-mingw32-gcc -O2 -Wall -s -o /wine/$f.exe /ime/$f.c || exit 1; done && \
    x86_64-w64-mingw32-gcc -O2 -Wall -s -shared -o /wine/rb-menu.dll /ime/rb-menu.c -lole32 -luuid; fi
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w" -o /remote-browser .

# 카카오톡이 이모지를 그릴 수 있게 한글 글꼴에 이모지를 합친다 (x64만)
FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979 AS fonts
COPY docker/emoji-font.py /
RUN set -e; mkdir /fonts; if [ "$(dpkg --print-architecture)" = amd64 ]; then \
      apt-get update; apt-get install -y --no-install-recommends ca-certificates curl python3-fonttools fonts-noto-cjk; \
      from=https://raw.githubusercontent.com/google/fonts/8b0a1d0f5983c89bc2b93f1b5fb55f9e252744b5/ofl/notoemoji; \
      curl -fsSL --retry 3 -o /emoji.ttf "$from/NotoEmoji%5Bwght%5D.ttf"; curl -fsSL --retry 3 -o /fonts/OFL.txt "$from/OFL.txt"; \
      echo "de6c18832938afc99caf132b39d6a30a19bac7f2e812e28db2535b4608d27551  /emoji.ttf" | sha256sum -c; \
      echo "500bb1ccf43df7bbb522112f9133a52b16e1c35e809632f5d8609b179152de5b  /fonts/OFL.txt" | sha256sum -c; \
      python3 -I /emoji-font.py /emoji.ttf /fonts; chmod 644 /fonts/*; fi

FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979 AS base
# Chrome은 이미지에 넣지 않는다. 필요한 라이브러리만 남기고, 본체는 첫 실행 때 받는다.
# Intel GPU는 세대에 따라 인코딩에 non-free 드라이버나 i965가 필요하다.
RUN set -e; sed -i 's/^Components: main$/Components: main non-free/' /etc/apt/sources.list.d/debian.sources; apt-get update; \
    arch=$(dpkg --print-architecture); \
    x64=""; if [ "$arch" = amd64 ]; then x64="intel-media-va-driver-non-free i965-va-driver osslsigncode"; fi; \
    apt-get install -y --no-install-recommends \
      ca-certificates curl tini util-linux tzdata \
      git openssh-client ripgrep jq less nano unzip procps python3 \
      dbus gnome-keyring libnotify4 libsecret-1-0 libglib2.0-bin libpipewire-0.3-0 libatspi2.0-0 libxtst6 libgbm1 libxcb-dri3-0 \
      xdg-desktop-portal xdg-desktop-portal-gtk bubblewrap socat \
      xvfb tigervnc-standalone-server openbox x11-xserver-utils x11-xkb-utils xkb-data xclip \
      pulseaudio libyuv0 \
      gstreamer1.0-plugins-base gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly \
      gstreamer1.0-pulseaudio gstreamer1.0-x mesa-va-drivers $x64 \
      fonts-noto-cjk fonts-noto-color-emoji fonts-liberation; \
    curl -fsSL -o /usr/share/keyrings/google-chrome.asc https://dl.google.com/linux/linux_signing_key.pub; \
    curl -fsSL -o /usr/share/keyrings/claude-desktop.asc https://downloads.claude.ai/claude-desktop/key.asc; \
    curl -fsSL -o /tmp/chrome.deb "https://dl.google.com/linux/direct/google-chrome-stable_current_${arch}.deb"; \
    apt-get install -y --no-install-recommends /tmp/chrome.deb; \
    dpkg --purge google-chrome-stable; \
    rm -rf /opt/google /tmp/chrome.deb /var/lib/apt/lists/* /etc/apt/sources.list.d/google-chrome*; \
    mkdir -p /opt
FROM base
# app은 문지기(로그인), dev는 Claude, kakao는 카카오톡을 실행한다. Chrome은 계정마다 64001번(64002번은 빼고)부터, 화면을 맡는 프로그램은 거기서 1000을 뺀 번호를 쓴다.
# Wine은 카카오톡을 처음 켤 때 kakao의 폴더에 받는다. 정해진 자리에서만 돌아서 그곳을 가리키게 한다.
RUN set -e; groupadd -g 64000 app; useradd -m -u 64000 -g app app; \
    groupadd -g 1000 dev; useradd -M -d /data/dev -s /bin/bash -u 1000 -g dev dev; \
    groupadd -g 64002 kakao; useradd -M -d /data/kakao -s /usr/sbin/nologin -u 64002 -g kakao kakao; \
    install -d -o dev -g dev /workspace; \
    if [ "$(dpkg --print-architecture)" = amd64 ]; then \
      for d in lib/wine lib/x86_64-linux-gnu/wine share/wine; do ln -s "/data/kakao/.local/lib/wine/usr/$d" "/usr/$d"; done; \
    fi
COPY docker/themes /usr/share/themes/
COPY docker/openbox.xml docker/dbus.conf docker/kakao.reg /etc/remote-browser/
COPY docker/chrome-policy.json /etc/opt/chrome/policies/managed/remote-browser.json
COPY docker/chrome.list docker/chrome-apt.conf docker/claude.list ime/immodules.cache /etc/remote-browser/
COPY docker/chrome-update.sh /usr/local/bin/chrome-update
COPY docker/google-chrome-stable /usr/local/bin/google-chrome-stable
COPY docker/claude-update.sh /usr/local/bin/claude-update
COPY docker/run-claude.sh /usr/local/bin/run-claude
COPY docker/claude-desktop.sh /usr/local/bin/claude-desktop
COPY docker/kakaotalk.sh /usr/local/bin/kakaotalk
COPY docker/wine-slim.py docker/wine-emoji.py /usr/local/lib/remote-browser/
# Claude의 파일 선택을 사용자의 브라우저로 넘기는 포털
COPY docker/files.portal /usr/share/xdg-desktop-portal/portals/remote-browser.portal
COPY docker/files.service /usr/share/dbus-1/services/org.freedesktop.impl.portal.desktop.remotebrowser.service
COPY docker/portals.conf /etc/xdg/xdg-desktop-portal/portals.conf
COPY docker/xdg-open.sh /usr/local/bin/xdg-open
COPY docker/entrypoint.sh /entrypoint.sh
COPY --from=build /ko_KR.utf8 /usr/lib/locale/ko_KR.utf8
COPY --from=build /im-rb.so /rb-shm.so /wine/ /usr/lib/remote-browser/
COPY --from=fonts /fonts /usr/lib/remote-browser/fonts
COPY --from=build /remote-browser /usr/local/bin/remote-browser

ENV DISPLAY=:0 DATA_DIR=/data PORT=8080 GST_REGISTRY_FORK=no
VOLUME /data
EXPOSE 8080/tcp 8080/udp
HEALTHCHECK --interval=30s --timeout=5s --start-period=10m CMD ["remote-browser", "healthcheck"]
STOPSIGNAL SIGTERM
ENTRYPOINT ["tini", "--", "/entrypoint.sh"]
