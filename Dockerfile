FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/index.html web/tsconfig.json web/vite.config.ts ./
COPY web/public ./public
COPY web/build-worker.mjs ./
COPY web/src ./src
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/
COPY --from=frontend /web/dist ./web/dist
ARG BUILD=dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=vendor -trimpath -ldflags="-s -w -X main.build=${BUILD}" -o /home-keep ./cmd/server

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata rclone ffmpeg
COPY --from=build /home-keep /home-keep
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/home-keep"]
