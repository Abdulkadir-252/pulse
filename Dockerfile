# syntax=docker/dockerfile:1

# ---- Build stage: compile a static binary --------------------------------
FROM golang:1.27-alpine AS build
WORKDIR /src
# Copy go.mod first so the dependency layer is cached between code changes.
COPY go.mod ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/pulse ./cmd/pulse

# ---- Runtime stage: distroless, no shell, no package manager, non-root ---
FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/Abdulkadir-252/pulse" \
      org.opencontainers.image.description="Pulse: HTTP uptime monitor with Prometheus metrics" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/pulse /pulse
COPY config.example.json /etc/pulse/config.json
ENV PULSE_CONFIG=/etc/pulse/config.json \
    PULSE_ADDR=:8080
EXPOSE 8080
USER nonroot:nonroot
# Distroless has no curl, so the binary checks itself.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/pulse", "-healthcheck"]
ENTRYPOINT ["/pulse"]
