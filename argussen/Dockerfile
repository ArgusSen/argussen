# ArgusSen – everything is built from source here, so the app can be built by Home Assistant itself (from this
# repository) and by the GitHub workflow (ready images). Versions and downloads are pinned and checked. Built natively per architecture (amd64, aarch64).

# ---- the ArgusSen server (Go, static) ----
FROM golang:1.27.5-trixie AS server
ARG BUILD_VERSION=dev
ARG GO_TAGS=
WORKDIR /src
COPY server/ ./
RUN CGO_ENABLED=0 go build -tags "${GO_TAGS}" -trimpath -ldflags "-s -w -X main.version=${BUILD_VERSION}" -o /out/argus .
# the licences of everything that is built into the program go along with it
COPY LICENSE THIRD_PARTY_NOTICES.md /out/licenses/
RUN set -e; cp /usr/local/go/LICENSE /out/licenses/go.txt; \
    go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' . | sort -u | while read -r path dir; do \
      for f in "$dir"/*LICENSE* "$dir"/COPYING* "$dir"/NOTICE*; do [ ! -f "$f" ] || cp "$f" "/out/licenses/$(echo "$path" | tr / _)-$(basename "$f")"; done; \
      ls /out/licenses/"$(echo "$path" | tr / _)"-* >/dev/null; \
    done

# ---- built-in AI: argussen-ai (Go, part of ArgusSen) on ONNX Runtime (MIT) ----
FROM golang:1.27.5-trixie AS ai
ARG TARGETARCH
RUN apt-get update \
    && apt-get install -y --no-install-recommends unzip \
    && rm -rf /var/lib/apt/lists/*
# ONNX Runtime 1.32.0: the shared library from Microsoft's official Python wheel (PyPI), checked with SHA-256
RUN set -e; \
    case "${TARGETARCH}" in \
      amd64) W=a3/81/55845186c20cba59f614991f4065dea148e48eeb9749893768c85ce64327/onnxruntime-1.32.0-cp312-cp312-manylinux_2_28_x86_64.whl; \
             S=99e1074c4b2197accd5073052a465361be17b89c093b8ffb6e6bd8f986c52df8 ;; \
      arm64) W=4a/8f/1e43fb994513c7c7a9c6965272ef89d963c1bd4080993a6267bf913701d1/onnxruntime-1.32.0-cp312-cp312-manylinux_2_28_aarch64.whl; \
             S=e36c187006e7a7c8b8d6d57f1a209dd63f52430dca6c282b177718ad6b841054 ;; \
      *) echo "unsupported architecture ${TARGETARCH}"; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/ort.whl "https://files.pythonhosted.org/packages/${W}"; \
    echo "${S}  /tmp/ort.whl" | sha256sum -c -; \
    mkdir -p /out; \
    unzip -j /tmp/ort.whl onnxruntime/capi/libonnxruntime.so.1.32.0 onnxruntime/LICENSE onnxruntime/ThirdPartyNotices.txt -d /out; \
    cd /out; mv libonnxruntime.so.1.32.0 libonnxruntime.so; mv LICENSE LICENSE.onnxruntime; \
    mv ThirdPartyNotices.txt ThirdPartyNotices.onnxruntime.txt; \
    rm /tmp/ort.whl
WORKDIR /src
COPY ai/ ./
RUN go build -trimpath -ldflags "-s -w" -o /out/argussen-ai .

# ---- the standalone server without Docker: the contents of the package install.sh unpacks (docker build --target package --output …) ----
FROM scratch AS package
COPY --from=server /out/argus /argus
COPY --from=server /out/licenses /licenses
COPY --from=ai /out/ /ai/
COPY web /web
COPY models.sh /models.sh
COPY --chmod=755 standalone/start.sh /start.sh

# ---- the standalone server (docker build --target standalone): ArgusSen without Home Assistant ----
FROM debian:trixie-slim AS standalone
ARG BUILD_VERSION=dev
RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg tzdata ca-certificates curl jq \
    && rm -rf /var/lib/apt/lists/*
COPY --from=server /out/argus /usr/bin/argus
COPY --from=server /out/licenses /opt/argus/licenses
COPY --from=ai /out/ /opt/argus/ai/
COPY web /opt/argus/web
COPY models.sh /opt/argus/models.sh
COPY standalone/start.sh /usr/bin/argussen-start
RUN chmod a+x /usr/bin/argussen-start /usr/bin/argus
LABEL org.opencontainers.image.title="ArgusSen server" \
      org.opencontainers.image.description="ArgusSen – a lightweight NVR with built-in AI, as a standalone server" \
      org.opencontainers.image.version="${BUILD_VERSION}" \
      org.opencontainers.image.source="https://github.com/ArgusSen/argussen" \
      org.opencontainers.image.licenses="MIT"
VOLUME ["/data", "/recordings"]
EXPOSE 8080
CMD ["/usr/bin/argussen-start"]

# ---- the Home Assistant app (the last stage = what Home Assistant builds) ----
FROM ghcr.io/home-assistant/base-debian:trixie-2026.11.0
ARG BUILD_ARCH
ARG BUILD_VERSION=dev
RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg tzdata ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=server /out/argus /usr/bin/argus
COPY --from=server /out/licenses /opt/argus/licenses
COPY --from=ai /out/ /opt/argus/ai/
COPY web /opt/argus/web
COPY integration /opt/argus/integration
COPY blueprints /opt/argus/blueprints
COPY models.sh /opt/argus/models.sh
COPY run.sh /run.sh
RUN chmod a+x /run.sh /usr/bin/argus

LABEL io.hass.type="app" \
      io.hass.name="ArgusSen" \
      io.hass.version="${BUILD_VERSION}" \
      io.hass.arch="${BUILD_ARCH}" \
      org.opencontainers.image.licenses="MIT"

CMD ["/run.sh"]
