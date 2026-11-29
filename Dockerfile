FROM golang:1.22-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/evuedit .

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates ffmpeg imagemagick \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 evuedit \
    && useradd --system --uid 10001 --gid evuedit --home-dir /data evuedit \
    && mkdir -p /data /tmp \
    && chown 10001:10001 /data /tmp

COPY --from=build /out/evuedit /usr/local/bin/evuedit

ENV HOME=/data
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080
USER 10001:10001

ENTRYPOINT ["/usr/local/bin/evuedit", "serve", "--listen", "0.0.0.0:8080", "--data-dir", "/data"]
