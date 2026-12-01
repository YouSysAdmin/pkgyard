# Build the console SPA.
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Build the binaries. Pure Go, so CGO stays off and the result runs on
# any matching-arch base image. pkgyard-server embeds the console built
# above, pkgyard is the operator CLI beside it.
FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=devel
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/yousysadmin/pkgyard/pkg.Version=${VERSION}" \
    -o /out/pkgyard-server ./cmd/pkgyard-server \
 && CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/yousysadmin/pkgyard/pkg.Version=${VERSION}" \
    -o /out/pkgyard ./cmd/pkgyard

# The server image, with the operator CLI beside it for a docker exec.
FROM alpine:3.24 AS server
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H -u 1000 pkgyard
COPY --from=build /out/pkgyard-server /usr/local/bin/pkgyard-server
COPY --from=build /out/pkgyard /usr/local/bin/pkgyard
USER pkgyard
WORKDIR /data
# HTTP console, API and repositories.
EXPOSE 3000
VOLUME /data
ENTRYPOINT ["pkgyard-server"]
CMD ["serve"]

# The operator CLI image, for pipelines that publish packages. No entrypoint and root, so it works as a CI job
# container as it is.
FROM alpine:3.24 AS cli
RUN apk add --no-cache ca-certificates
COPY --from=build /out/pkgyard /usr/local/bin/pkgyard
CMD ["pkgyard", "--help"]
