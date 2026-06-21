FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /bin/api ./cmd/api && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /bin/mock-email ./cmd/mock-email

FROM alpine:3.23
RUN adduser -D -u 10001 app
USER app
COPY --from=build /bin/api /api
COPY --from=build /bin/mock-email /mock-email
EXPOSE 8080 8081
ENTRYPOINT ["/api"]
