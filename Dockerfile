FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /storage ./cmd/storage && mkdir /data

FROM scratch
# to reach an S3 service and the app over https
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /storage /storage
COPY --from=build --chown=65532:65532 /data /data
USER 65532:65532
ENV DATA=/data ADDR=:8080
ENTRYPOINT ["/storage"]
CMD ["serve"]
