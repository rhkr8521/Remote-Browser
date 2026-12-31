FROM golang:1.26-trixie AS build
RUN apt-get update && apt-get install -y --no-install-recommends libgstreamer1.0-dev libgstreamer-plugins-base1.0-dev libyuv-dev && rm -rf /var/lib/apt/lists/*
WORKDIR /src
# 원격 입력창 안에서 한글을 조합해 보여 주는 GTK 입력기
RUN apt-get update && apt-get install -y --no-install-recommends libgtk-3-dev && rm -rf /var/lib/apt/lists/*
COPY ime/im-rb.c /ime/
RUN gcc -O2 -Wall -Wno-unused-parameter -shared -fPIC -o /im-rb.so /ime/im-rb.c $(pkg-config --cflags --libs gtk+-3.0 gio-unix-2.0)
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w" -o /remote-browser .

FROM debian:trixie-slim AS base
# Chrome은 이미지에 넣지 않는다. 필요한 라이브러리만 남기고, 본체는 첫 실행 때 받는다.
# Intel GPU는 세대에 따라 인코딩에 non-free 드라이버나 i965가 필요하다.
RUN set -e; sed -i 's/^Components: main$/Components: main non-free/' /etc/apt/sources.list.d/debian.sources; apt-get update; \
    arch=$(dpkg --print-architecture); \
    gpu=""; if [ "$arch" = amd64 ]; then gpu="intel-media-va-driver-non-free i965-va-driver"; fi; \
    apt-get install -y --no-install-recommends \
      ca-certificates curl tini util-linux tzdata \
      git openssh-client ripgrep jq less nano unzip procps python3 \
      dbus gnome-keyring libnotify4 libsecret-1-0 libglib2.0-bin libpipewire-0.3-0 libatspi2.0-0 libxtst6 libgbm1 libxcb-dri3-0 \
      xdg-desktop-portal xdg-desktop-portal-gtk bubblewrap socat \
      xvfb tigervnc-standalone-server openbox x11-xserver-utils x11-xkb-utils xkb-data xclip \
      pulseaudio libyuv0 \
      gstreamer1.0-plugins-base gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly \
      gstreamer1.0-pulseaudio gstreamer1.0-x mesa-va-drivers $gpu \
      fonts-noto-cjk fonts-noto-color-emoji fonts-liberation; \
    curl -fsSL -o /usr/share/keyrings/google-chrome.asc https://dl.google.com/linux/linux_signing_key.pub; \
    curl -fsSL -o /usr/share/keyrings/claude-desktop.asc https://downloads.claude.ai/claude-desktop/key.asc; \
    curl -fsSL -o /tmp/chrome.deb "https://dl.google.com/linux/direct/google-chrome-stable_current_${arch}.deb"; \
    apt-get install -y --no-install-recommends /tmp/chrome.deb; \
    dpkg --purge google-chrome-stable; \
    rm -rf /opt/google /tmp/chrome.deb /var/lib/apt/lists/* /etc/apt/sources.list.d/google-chrome*; \
    mkdir -p /opt
FROM base
# app은 문지기(로그인), dev는 Claude 앱을 실행한다. Chrome은 계정마다 64001번부터 쓴다.
RUN set -e; groupadd -g 64000 app; useradd -m -u 64000 -g app app; \
    groupadd -g 1000 dev; useradd -M -d /data/dev -s /bin/bash -u 1000 -g dev dev; \
    install -d -o dev -g dev /workspace
COPY docker/openbox.xml docker/dbus.conf /etc/remote-browser/
COPY docker/chrome-policy.json /etc/opt/chrome/policies/managed/remote-browser.json
COPY docker/chrome.list docker/chrome-apt.conf docker/claude.list ime/immodules.cache /etc/remote-browser/
COPY docker/chrome-update.sh /usr/local/bin/chrome-update
COPY docker/google-chrome-stable /usr/local/bin/google-chrome-stable
COPY docker/claude-update.sh /usr/local/bin/claude-update
COPY docker/run-claude.sh /usr/local/bin/run-claude
COPY docker/claude-desktop.sh /usr/local/bin/claude-desktop
COPY docker/xdg-open.sh /usr/local/bin/xdg-open
COPY docker/entrypoint.sh /entrypoint.sh
COPY --from=build /im-rb.so /usr/lib/remote-browser/im-rb.so
COPY --from=build /remote-browser /usr/local/bin/remote-browser

ENV DISPLAY=:0 DATA_DIR=/data PORT=8080 GST_REGISTRY_FORK=no
VOLUME /data
EXPOSE 8080/tcp 8080/udp
HEALTHCHECK --interval=30s --timeout=5s --start-period=10m CMD ["remote-browser", "healthcheck"]
STOPSIGNAL SIGTERM
ENTRYPOINT ["tini", "--", "/entrypoint.sh"]
