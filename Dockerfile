FROM node:22-alpine AS frontend
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/bili2wish .

FROM alpine:3.23
RUN adduser -D -H app \
  && mkdir /data \
  && chown app:app /data
WORKDIR /app
COPY --from=backend /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=backend /out/bili2wish /app/bili2wish
COPY --from=frontend /src/web/dist /app/web/dist
ENV LISTEN_ADDR=0.0.0.0:8080 DATA_DIR=/data
USER app
EXPOSE 8080
ENTRYPOINT ["/app/bili2wish"]
