FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bijih ./cmd/bijih

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/bijih /bijih
EXPOSE 8080
ENTRYPOINT ["/bijih", "serve", "--addr", "0.0.0.0:8080", "--data-dir", "/data"]
