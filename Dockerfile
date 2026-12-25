# syntax=docker/dockerfile:1
FROM golang:1.24-bookworm AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/veratheon ./cmd/veratheon \
 && CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/vthlog ./cmd/vthlog

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates tmux git openssh-client \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -m -u 10001 -s /bin/bash veratheon \
    && install -d -m 700 -o veratheon -g veratheon /data/veratheon
COPY --from=builder /out/veratheon /usr/local/bin/veratheon
COPY --from=builder /out/vthlog /usr/local/bin/vthlog

ENV VERATHEON_HOME=/data/veratheon
ENV VERATHEON_PORT=8372
VOLUME ["/data/veratheon"]
EXPOSE 8372

USER veratheon
ENTRYPOINT ["/usr/local/bin/veratheon"]
CMD ["serve", "--port", "8372"]
