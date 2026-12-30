FROM node:24-alpine AS web-source
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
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
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/...

FROM alpine:3.22
COPY --from=build /out/ /app/
USER nobody
CMD ["/app/api"]
