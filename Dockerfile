FROM node:24-alpine AS console
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN npm run build

FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go schema.sql ./
COPY rpc ./rpc
COPY --from=console /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /forgeflow .

FROM alpine:3.22
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 forge
COPY --from=build /forgeflow /usr/local/bin/forgeflow
USER forge
WORKDIR /home/forge
EXPOSE 8080 9091
ENTRYPOINT ["forgeflow"]
CMD ["serve"]
