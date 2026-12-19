FROM golang:1.27.5-alpine AS build
ENV GOMAXPROCS=2 GOMEMLIMIT=640MiB GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o /shasti ./cmd/shasti

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /shasti /shasti
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/shasti"]
