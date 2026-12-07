FROM golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /campusclaw .

FROM alpine:3.22
ARG APP_REVISION=local
LABEL org.opencontainers.image.revision=$APP_REVISION
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN addgroup -S app && adduser -S -G app app && mkdir /uploads && chown app:app /uploads
USER app
COPY --from=build /campusclaw /campusclaw
EXPOSE 8081
CMD ["/campusclaw"]
