FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /token-helper-auth .

FROM alpine:3.20
RUN adduser -D -H app
USER app
COPY --from=build /token-helper-auth /usr/local/bin/token-helper-auth
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/token-helper-auth"]
