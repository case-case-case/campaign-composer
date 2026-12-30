FROM node:24-alpine AS web-source
WORKDIR /web
COPY web/package.json web/package-lock.json ./
# npm waits very long for a download that hangs. After three minutes it starts again,
# with what has already arrived. The second time it may take as long as it needs.
RUN timeout 180 npm ci --no-audit --no-fund || npm ci --no-audit --no-fund
COPY web/ ./

FROM web-source AS web
RUN npm run build

FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# web/embed.go puts it into the binaries.
COPY --from=web /web/dist/ ./web/dist/
# The compile cache is deleted in the same step. Otherwise every change of the code
# would leave a whole one behind in Docker's build cache.
RUN GOCACHE=/tmp/go-build CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/... && rm -rf /tmp/go-build

FROM alpine:3.22
COPY --from=build /out/ /app/
USER nobody
CMD ["/app/api"]
