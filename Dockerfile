# Baut den Screeno-Server. ffmpeg liegt im Laufzeitbild, damit Videos
# zu den Fassungen für den Bildschirm werden.
#
#   docker build -t screeno .
#   docker compose up -d --build

FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/screeno ./cmd/screeno

FROM debian:bookworm-slim
RUN apt-get update \
	&& apt-get install -y --no-install-recommends \
		ca-certificates \
		ffmpeg \
		tzdata \
		wget \
	&& rm -rf /var/lib/apt/lists/* \
	&& useradd --system --home-dir /var/lib/screeno --shell /usr/sbin/nologin screeno \
	&& mkdir -p /var/lib/screeno \
	&& chown screeno:screeno /var/lib/screeno

COPY --from=build /out/screeno /usr/bin/screeno

ENV SCREEN_ADDR=:8090 \
	SCREEN_DATA=/var/lib/screeno \
	TZ=Europe/Berlin

USER screeno
WORKDIR /var/lib/screeno
EXPOSE 8090
VOLUME /var/lib/screeno

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
	CMD wget -qO- http://127.0.0.1:8090/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/bin/screeno"]
