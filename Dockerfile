FROM golang:1.27-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
COPY web/ web/
RUN CGO_ENABLED=0 go build -trimpath -o /out/ratingenjoyer ./cmd/ratingenjoyer

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/ratingenjoyer /ratingenjoyer
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/ratingenjoyer"]
