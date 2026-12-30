FROM golang:1.26-trixie AS build
RUN apt-get update && apt-get install -y --no-install-recommends libgstreamer1.0-dev libgstreamer-plugins-base1.0-dev libyuv-dev && rm -rf /var/lib/apt/lists/*
WORKDIR /src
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
      xvfb tigervnc-standalone-server openbox x11-xserver-utils x11-xkb-utils xkb-data xclip \
      pulseaudio libyuv0 \
      gstreamer1.0-plugins-base gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly \
      gstreamer1.0-pulseaudio gstreamer1.0-x mesa-va-drivers $gpu \
      fonts-noto-cjk fonts-noto-color-emoji fonts-liberation; \
    curl -fsSL -o /usr/share/keyrings/google-chrome.asc https://dl.google.com/linux/linux_signing_key.pub; \
    curl -fsSL -o /tmp/chrome.deb "https://dl.google.com/linux/direct/google-chrome-stable_current_${arch}.deb"; \
    apt-get install -y --no-install-recommends /tmp/chrome.deb; \
    dpkg --purge google-chrome-stable; \
    rm -rf /opt/google /tmp/chrome.deb /var/lib/apt/lists/* /etc/apt/sources.list.d/google-chrome*; \
    mkdir -p /opt; useradd -m -u 1000 app
FROM base
COPY docker/openbox.xml /etc/remote-browser/openbox.xml
COPY docker/chrome-policy.json /etc/opt/chrome/policies/managed/remote-browser.json
COPY docker/chrome.list docker/chrome-apt.conf /etc/remote-browser/
COPY docker/chrome-update.sh /usr/local/bin/chrome-update
COPY docker/google-chrome-stable /usr/local/bin/google-chrome-stable
COPY docker/entrypoint.sh /entrypoint.sh
COPY --from=build /remote-browser /usr/local/bin/remote-browser

ENV DISPLAY=:0 DATA_DIR=/data PORT=8080 GST_REGISTRY_FORK=no
VOLUME /data
EXPOSE 8080/tcp 8080/udp
HEALTHCHECK --interval=30s --timeout=5s --start-period=10m CMD ["remote-browser", "healthcheck"]
STOPSIGNAL SIGTERM
ENTRYPOINT ["tini", "--", "/entrypoint.sh"]
