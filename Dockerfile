FROM golang:1.26-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/botsetup ./cmd/botsetup

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
WORKDIR /app
RUN mkdir -p /app/data && chown -R 65532:65532 /app
COPY --from=build /out/api /usr/local/bin/api
COPY --from=build /out/botsetup /usr/local/bin/botsetup
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["api"]
