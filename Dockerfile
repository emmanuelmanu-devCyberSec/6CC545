ARG GO_IMAGE=golang:1.27.3-bookworm
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY source/go.mod source/go.sum ./
RUN go mod download
COPY source/ ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/node ./cmd/node
RUN CGO_ENABLED=0 go build -trimpath -o /out/probe ./cmd/probe

FROM build AS test
RUN CGO_ENABLED=1 go test ./... -count=1 -timeout 60s

FROM build AS acceptance
RUN CGO_ENABLED=1 go test -race -tags acceptance ./... -count=1 -timeout 120s

FROM debian:bookworm-slim AS runtime
RUN mkdir -p /app /data && chown -R 65532:65532 /app /data
COPY --from=build /out/node /app/node
COPY --from=build /out/probe /app/probe
USER 65532:65532
WORKDIR /app
EXPOSE 8443 9443 9444
ENTRYPOINT ["/app/node"]
